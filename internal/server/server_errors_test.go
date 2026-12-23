package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("file permission checks do not apply to root")
	}
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
}

// fakePS puts a fake `ps` first (and only) on PATH so the running-client check
// reads a canned process list instead of this machine's.
func fakePS(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if body != "" {
		put(t, filepath.Join(dir, "ps"), "#!/bin/sh\n"+body+"\n")
		chmod(t, filepath.Join(dir, "ps"), 0o755)
	}
	t.Setenv("PATH", dir)
}

const (
	retailDir = "_retail_"
	account   = "TESTACC"
)

func acct(root string, parts ...string) string {
	return filepath.Join(append([]string{root, retailDir, "WTF", "Account", account}, parts...)...)
}

func addonsDir(root string, parts ...string) string {
	return filepath.Join(append([]string{root, retailDir, "Interface", "AddOns"}, parts...)...)
}

// allTools lists one call per tool that needs a flavor, each with arguments
// that are otherwise valid for the fixture.
func allTools() map[string]obj {
	return map[string]obj{
		"wow_characters":         {},
		"wow_addons":             {},
		"wow_addon":              {"name": "TestAddon"},
		"wow_addon_set_enabled":  {"addons": []string{"TestAddon"}, "enabled": true, "all_characters": true},
		"wow_cvars":              {},
		"wow_cvar_set":           {"name": "x", "value": "1"},
		"wow_saved_variables":    {"addon": "TestAddon"},
		"wow_saved_variable_set": {"addon": "TestAddon", "path": "A.b", "value_json": "1"},
		"wow_keybindings":        {},
		"wow_macros":             {},
		"wow_addon_file":         {"addon": "TestAddon"},
		"wow_addon_grep":         {"pattern": "x"},
	}
}

func TestEveryToolReportsAnUnknownFlavorOrMissingInstall(t *testing.T) {
	good := start(t, Options{Root: fixtureCopy(t), AllowRunning: true})
	none := start(t, Options{Root: t.TempDir(), AllowRunning: true})
	for name, args := range allTools() {
		withFlavor := obj{"flavor": "nope"}
		for k, v := range args {
			withFlavor[k] = v
		}
		if _, e := call(t, good, name, withFlavor); !strings.Contains(e, "no flavor") {
			t.Errorf("%s with an unknown flavor: %q", name, e)
		}
		if _, e := call(t, none, name, args); !strings.Contains(e, "WOW_ROOT") {
			t.Errorf("%s with no install: %q", name, e)
		}
	}
}

func TestScopeErrors(t *testing.T) {
	root := fixtureCopy(t)
	// An account folder whose name the validators refuse, holding a character.
	put(t, filepath.Join(root, retailDir, "WTF", "Account", "A..B", "Realm", "Weird", "AddOns.txt"), "")
	cs := start(t, Options{Root: root, AllowRunning: true})
	for _, tool := range []string{"wow_keybindings", "wow_macros"} {
		for args, want := range map[string]string{
			`realm`:       "realm was given without a character",
			`account`:     "no account",
			`character`:   "no character",
			`pairaccount`: "several accounts exist",
			`weird`:       "must not contain",
		} {
			in := obj{}
			switch args {
			case "realm":
				in = obj{"realm": "Testrealm"}
			case "account":
				in = obj{"account": "nope"}
			case "character":
				in = obj{"character": "Nobody"}
			case "weird":
				in = obj{"character": "Weird"}
			}
			if _, e := call(t, cs, tool, in); !strings.Contains(e, want) {
				t.Errorf("%s %s: %q, want %q", tool, args, e, want)
			}
		}
	}
}

func TestBindingsAndMacrosFilesMustExist(t *testing.T) {
	cs := start(t, Options{Root: fixtureCopy(t)})
	args := obj{"character": "Altchar"}
	for _, tool := range []string{"wow_keybindings", "wow_macros"} {
		if _, e := call(t, cs, tool, args); !strings.Contains(e, "no such file") {
			t.Errorf("%s for a character without the file: %q", tool, e)
		}
	}
	if _, e := call(t, cs, "wow_saved_variables", obj{"addon": "TestAddon", "realm": "Testrealm"}); !strings.Contains(e, "realm was given without a character") {
		t.Errorf("saved_variables scope error: %q", e)
	}
}

func TestEmptyBindingsAndMacrosAreEmptyLists(t *testing.T) {
	root := fixtureCopy(t)
	put(t, acct(root, "bindings-cache.wtf"), "")
	put(t, acct(root, "macros-cache.txt"), "")
	cs := start(t, Options{Root: root})
	if r := mustCall(t, cs, "wow_keybindings", obj{}); num(r, "count") != 0 || r["bindings"] == nil {
		t.Errorf("bindings = %v", r)
	}
	if r := mustCall(t, cs, "wow_macros", obj{}); num(r, "count") != 0 || r["macros"] == nil {
		t.Errorf("macros = %v", r)
	}
}

func TestSetEnabledValidation(t *testing.T) {
	root := fixtureCopy(t)
	cs := start(t, Options{Root: root, AllowRunning: true})
	cases := []struct {
		name string
		args obj
		want string
	}{
		{"empty list", obj{"addons": []string{}, "enabled": true, "all_characters": true}, "addons is empty"},
		{"name with separators", obj{"addons": []string{"../x"}, "enabled": true, "all_characters": true}, "must not contain"},
		{"name with colon", obj{"addons": []string{"a:b"}, "enabled": true, "all_characters": true}, "must not contain ':'"},
		{"unknown account filter", obj{"addons": []string{"TestAddon"}, "enabled": true, "all_characters": true, "account": "other"}, "no characters found"},
		{"unknown character", obj{"addons": []string{"TestAddon"}, "enabled": true, "character": "Nobody"}, "no character"},
	}
	for _, c := range cases {
		if _, e := call(t, cs, "wow_addon_set_enabled", c.args); !strings.Contains(e, c.want) {
			t.Errorf("%s: %q, want %q", c.name, e, c.want)
		}
	}
	// A character whose AddOns.txt cannot be read stops the run.
	bad := fixtureCopy(t)
	txt := acct(bad, "Testrealm", "Testchar", "AddOns.txt")
	if err := os.Remove(txt); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(txt, 0o755); err != nil {
		t.Fatal(err)
	}
	cs2 := start(t, Options{Root: bad, AllowRunning: true})
	if _, e := call(t, cs2, "wow_addon_set_enabled", obj{"addons": []string{"TestAddon"}, "enabled": true, "character": "Testchar", "realm": "Testrealm"}); e == "" {
		t.Error("an unreadable AddOns.txt was ignored")
	}
}

func TestCVarSetValidation(t *testing.T) {
	root := fixtureCopy(t)
	cs := start(t, Options{Root: root, AllowRunning: true})
	cases := []struct {
		name string
		args obj
		want string
	}{
		{"empty name", obj{"name": " ", "value": "1"}, "invalid CVar name"},
		{"name with a space", obj{"name": "a b", "value": "1"}, "invalid CVar name"},
		{"name with a quote", obj{"name": "a\"b", "value": "1"}, "invalid CVar name"},
		{"value with a quote", obj{"name": "x", "value": "a\"b"}, "quotes or newlines"},
		{"value with a newline", obj{"name": "x", "value": "a\nb"}, "quotes or newlines"},
		{"account without character", obj{"name": "x", "value": "1", "account": account}, "only make sense together"},
		{"unknown character", obj{"name": "x", "value": "1", "character": "Nobody"}, "no character"},
	}
	for _, c := range cases {
		if _, e := call(t, cs, "wow_cvar_set", c.args); !strings.Contains(e, c.want) {
			t.Errorf("%s: %q, want %q", c.name, e, c.want)
		}
	}
	if r := mustCall(t, cs, "wow_cvar_set", obj{"name": "neverSet", "unset": true}); r["changed"] != false {
		t.Errorf("unset of a missing cvar = %v", r)
	}
	if _, e := call(t, cs, "wow_cvars", obj{"account": account}); !strings.Contains(e, "only make sense together") {
		t.Errorf("cvars account without character: %q", e)
	}
	if _, e := call(t, cs, "wow_cvars", obj{"character": "Nobody"}); !strings.Contains(e, "no character") {
		t.Errorf("cvars unknown character: %q", e)
	}
}

func TestCVarFileThatCannotBeRead(t *testing.T) {
	root := fixtureCopy(t)
	cfg := filepath.Join(root, retailDir, "WTF", "Config.wtf")
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	cs := start(t, Options{Root: root, AllowRunning: true})
	if _, e := call(t, cs, "wow_cvars", obj{}); e == "" {
		t.Error("wow_cvars hid a read error")
	}
	if _, e := call(t, cs, "wow_cvar_set", obj{"name": "x", "value": "1"}); e == "" {
		t.Error("wow_cvar_set hid a read error")
	}
}

func TestSavedVariableSetValidation(t *testing.T) {
	root := fixtureCopy(t)
	cs := start(t, Options{Root: root, AllowRunning: true})
	cases := []struct {
		name string
		args obj
		want string
	}{
		{"empty path", obj{"addon": "TestAddon", "path": "", "value_json": "1"}, "path is empty"},
		{"path with an empty segment", obj{"addon": "TestAddon", "path": "a..b", "value_json": "1"}, "empty segment"},
		{"missing value", obj{"addon": "TestAddon", "path": "A.b"}, "value_json is required"},
		{"unknown addon", obj{"addon": "Nope", "path": "A.b", "value_json": "1"}, "no addon"},
		{"bad json", obj{"addon": "TestAddon", "path": "A.b", "value_json": "{"}, "not valid JSON"},
		{"scope error", obj{"addon": "TestAddon", "path": "A.b", "value_json": "1", "realm": "Testrealm"}, "realm was given without a character"},
		{"bad variable name", obj{"addon": "TestAddon", "path": "end.b", "value_json": "1"}, "reserved word"},
		{"not a table", obj{"addon": "TestAddon", "path": "TestAddonGlobal.x", "value_json": "1"}, "not a table"},
		{"delete from a missing file", obj{"addon": "OldAddon", "path": "A.b", "delete": true}, "no SavedVariables file"},
	}
	for _, c := range cases {
		if _, e := call(t, cs, "wow_saved_variable_set", c.args); !strings.Contains(e, c.want) {
			t.Errorf("%s: %q, want %q", c.name, e, c.want)
		}
	}
	// Deleting something that is not there is a no-op, and creating a file reports it.
	r := mustCall(t, cs, "wow_saved_variable_set", obj{"addon": "TestAddon", "path": "NoSuchVar", "delete": true})
	if r["existed"] != false || str(r, "backup") != "" {
		t.Errorf("delete of a missing path = %v", r)
	}
	r = mustCall(t, cs, "wow_saved_variable_set", obj{"addon": "OldAddon", "path": "Fresh.v", "value_json": "2"})
	if r["created_file"] != true {
		t.Errorf("new file = %v", r)
	}
}

func TestSavedVariableFilesThatCannotBeParsedOrStatted(t *testing.T) {
	root := fixtureCopy(t)
	put(t, acct(root, "SavedVariables", "Broken.lua"), "x = @")
	put(t, acct(root, "SavedVariables", "Empty.lua"), "")
	put(t, addonsDir(root, "Broken", "Broken.toc"), "## Title: Broken\n")
	put(t, addonsDir(root, "Empty", "Empty.toc"), "## Title: Empty\n")
	cs := start(t, Options{Root: root, AllowRunning: true})
	if _, e := call(t, cs, "wow_saved_variables", obj{"addon": "Broken"}); !strings.Contains(e, "unexpected character") {
		t.Errorf("read of a broken file: %q", e)
	}
	if _, e := call(t, cs, "wow_saved_variable_set", obj{"addon": "Broken", "path": "x", "value_json": "1"}); !strings.Contains(e, "unexpected character") {
		t.Errorf("write of a broken file: %q", e)
	}
	r := mustCall(t, cs, "wow_saved_variables", obj{"addon": "Empty"})
	if vars, ok := r["variables"].([]any); !ok || len(vars) != 0 {
		t.Errorf("empty file variables = %v", r["variables"])
	}
	if _, e := call(t, cs, "wow_saved_variables", obj{"addon": "TestAddon", "path": "Missing.x"}); !strings.Contains(e, "nothing at path") {
		t.Errorf("missing path: %q", e)
	}
	if _, e := call(t, cs, "wow_saved_variables", obj{"addon": "TestAddon", "path": "[1"}); !strings.Contains(e, "not a JSON array") {
		t.Errorf("bad path: %q", e)
	}
	if _, e := call(t, cs, "wow_saved_variables", obj{"addon": "../x"}); !strings.Contains(e, "must not contain") {
		t.Errorf("bad addon: %q", e)
	}
	// SavedVariables is a file, so the stat fails with something other than "not found".
	bad := fixtureCopy(t)
	sv := acct(bad, "SavedVariables")
	if err := os.RemoveAll(sv); err != nil {
		t.Fatal(err)
	}
	put(t, sv, "not a folder")
	cs2 := start(t, Options{Root: bad, AllowRunning: true})
	if _, e := call(t, cs2, "wow_saved_variables", obj{"addon": "TestAddon"}); e == "" || strings.Contains(e, "has not saved anything") {
		t.Errorf("stat error: %q", e)
	}
	if _, e := call(t, cs2, "wow_saved_variable_set", obj{"addon": "TestAddon", "path": "A.b", "value_json": "1"}); e == "" {
		t.Error("write through a file-in-place-of-folder succeeded")
	}
}

func TestSavedVariablesSizeLimits(t *testing.T) {
	root := fixtureCopy(t)
	var sb strings.Builder
	sb.WriteString("Big = {\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&sb, "\t[\"key%03d\"] = {[\"a\"] = {[\"b\"] = \"%s\"}},\n", i, strings.Repeat("v", 80))
	}
	sb.WriteString("}\nScalar = \"" + strings.Repeat("s", 500) + "\"\n")
	put(t, acct(root, "SavedVariables", "Big.lua"), sb.String())
	put(t, addonsDir(root, "Big", "Big.toc"), "## Title: Big\n")
	cs := start(t, Options{Root: root, AllowRunning: true})

	// Deep tables are cut back one level at a time until they fit.
	r := mustCall(t, cs, "wow_saved_variables", obj{"addon": "Big", "path": "Big.key001", "depth": 5, "max_bytes": 60})
	if !strings.Contains(str(r, "note"), "depth reduced") {
		t.Errorf("note = %q (%v)", str(r, "note"), r)
	}
	// A table that does not fit even at depth 1 returns a key sample, capped at 200.
	r = mustCall(t, cs, "wow_saved_variables", obj{"addon": "Big", "path": "Big", "max_bytes": 300})
	data, _ := r["data"].(obj)
	if keys, _ := data["sample_keys"].([]any); len(keys) != 200 || num(data, "entries") != 300 {
		t.Errorf("sample = %v", data)
	}
	// A scalar that does not fit has no sample to give.
	if _, e := call(t, cs, "wow_saved_variables", obj{"addon": "Big", "path": "Scalar", "max_bytes": 100}); !strings.Contains(e, "raise max_bytes") {
		t.Errorf("scalar: %q", e)
	}
}

func TestAddonFileEdges(t *testing.T) {
	root := fixtureCopy(t)
	put(t, addonsDir(root, "TestAddon", "bin.dat"), "ab\x00cd")
	put(t, addonsDir(root, "TestAddon", "big.txt"), strings.Repeat("0123456789", 20))
	cs := start(t, Options{Root: root, AllowRunning: true})
	cases := []struct {
		name string
		args obj
		want string
	}{
		{"unknown addon", obj{"addon": "Nope"}, "no addon"},
		{"absolute path", obj{"addon": "TestAddon", "path": "/etc/passwd"}, "must be relative"},
		{"parent path", obj{"addon": "TestAddon", "path": "../OldAddon/old.lua"}, "must not contain '..'"},
		{"missing file", obj{"addon": "TestAddon", "path": "missing.lua"}, "no such file"},
		{"offset past the end", obj{"addon": "TestAddon", "path": "core.lua", "offset": 100000}, "outside the file"},
		{"negative offset", obj{"addon": "TestAddon", "path": "core.lua", "offset": -1}, "outside the file"},
		{"binary", obj{"addon": "TestAddon", "path": "bin.dat"}, "looks binary"},
	}
	for _, c := range cases {
		if _, e := call(t, cs, "wow_addon_file", c.args); !strings.Contains(e, c.want) {
			t.Errorf("%s: %q, want %q", c.name, e, c.want)
		}
	}
	r := mustCall(t, cs, "wow_addon_file", obj{"addon": "TestAddon", "path": "big.txt", "max_bytes": 50, "offset": 10})
	if r["truncated"] != true || num(r, "next_offset") != 60 || len(str(r, "content")) != 50 {
		t.Errorf("paged read = %v", r)
	}
	r = mustCall(t, cs, "wow_addon_file", obj{"addon": "TestAddon", "path": "."})
	if r["is_dir"] != true || len(list(r, "entries")) == 0 {
		t.Errorf("listing = %v", r)
	}
}

func TestAddonFileUnreadable(t *testing.T) {
	skipIfRoot(t)
	root := fixtureCopy(t)
	locked := addonsDir(root, "TestAddon", "locales")
	chmod(t, locked, 0o000)
	secret := addonsDir(root, "TestAddon", "secret.lua")
	put(t, secret, "x = 1\n")
	chmod(t, secret, 0o000)
	cs := start(t, Options{Root: root, AllowRunning: true})
	if _, e := call(t, cs, "wow_addon_file", obj{"addon": "TestAddon", "path": "locales"}); e == "" {
		t.Error("an unreadable folder was listed")
	}
	if _, e := call(t, cs, "wow_addon_file", obj{"addon": "TestAddon", "path": "secret.lua"}); e == "" {
		t.Error("an unreadable file was read")
	}
}

func TestAddonGrepEdges(t *testing.T) {
	root := fixtureCopy(t)
	put(t, addonsDir(root, "TestAddon", "long.lua"), "needle "+strings.Repeat("x", 500)+"\n")
	put(t, addonsDir(root, "TestAddon", "notes.txt"), "needle in a text file\n")
	cs := start(t, Options{Root: root, AllowRunning: true})
	if _, e := call(t, cs, "wow_addon_grep", obj{"pattern": "("}); !strings.Contains(e, "bad pattern") {
		t.Errorf("bad pattern: %q", e)
	}
	if _, e := call(t, cs, "wow_addon_grep", obj{"pattern": "x", "addon": "Nope"}); !strings.Contains(e, "no addon") {
		t.Errorf("unknown addon: %q", e)
	}
	r := mustCall(t, cs, "wow_addon_grep", obj{"pattern": "NEEDLE", "ignore_case": true, "addon": "TestAddon", "extensions": []string{".lua"}})
	ms := list(r, "matches")
	if len(ms) != 1 || !strings.HasSuffix(str(ms[0].(obj), "text"), "...") || len(str(ms[0].(obj), "text")) != 403 {
		t.Errorf("long line match = %v", r)
	}
	r = mustCall(t, cs, "wow_addon_grep", obj{"pattern": "needle", "extensions": []string{"txt"}})
	if num(r, "count") != 1 {
		t.Errorf("txt search = %v", r)
	}
}

func TestAddonGrepSkipsWhatItCannotRead(t *testing.T) {
	skipIfRoot(t)
	root := fixtureCopy(t)
	locked := addonsDir(root, "TestAddon", "locales")
	chmod(t, locked, 0o000)
	secret := addonsDir(root, "TestAddon", "secret.lua")
	put(t, secret, "needle\n")
	chmod(t, secret, 0o000)
	huge := addonsDir(root, "TestAddon", "huge.lua")
	put(t, huge, "needle\n")
	if err := os.Truncate(huge, grepMaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	cs := start(t, Options{Root: root, AllowRunning: true})
	r := mustCall(t, cs, "wow_addon_grep", obj{"pattern": "needle"})
	if num(r, "count") != 0 {
		t.Errorf("matches from unreadable or oversized files: %v", r)
	}
	// An unreadable AddOns folder is an error for the all-addons search.
	chmod(t, addonsDir(root), 0o000)
	if _, e := call(t, cs, "wow_addon_grep", obj{"pattern": "needle"}); e == "" {
		t.Error("an unreadable AddOns folder was ignored")
	}
}

func TestAddonDetailEdges(t *testing.T) {
	root := fixtureCopy(t)
	for i := 0; i < maxListedFiles+5; i++ {
		put(t, addonsDir(root, "TestAddon", "many", fmt.Sprintf("f%03d.lua", i)), "")
	}
	// A character whose AddOns.txt is unreadable is left out of enabled_on.
	txt := acct(root, "Testrealm2", "Altchar", "AddOns.txt")
	if err := os.Mkdir(txt, 0o755); err != nil {
		t.Fatal(err)
	}
	cs := start(t, Options{Root: root, AllowRunning: true})
	r := mustCall(t, cs, "wow_addon", obj{"name": "TestAddon"})
	if r["files_truncated"] != true || len(list(r, "files")) != maxListedFiles {
		t.Errorf("files = %d truncated=%v", len(list(r, "files")), r["files_truncated"])
	}
	if _, e := call(t, cs, "wow_addon", obj{"name": "Nope"}); !strings.Contains(e, "no addon") {
		t.Errorf("unknown addon: %q", e)
	}
	// A character folder with no files has no modified time.
	put(t, acct(root, "Testrealm", "Emptychar", ".keep"), "")
	if err := os.Remove(acct(root, "Testrealm", "Emptychar", ".keep")); err != nil {
		t.Fatal(err)
	}
	chars := mustCall(t, cs, "wow_characters", obj{})
	if chars == nil {
		t.Fatal("no characters result")
	}
}

func TestListingsReportUnreadableFolders(t *testing.T) {
	skipIfRoot(t)
	root := fixtureCopy(t)
	cs := start(t, Options{Root: root, AllowRunning: true})
	chmod(t, acct(root, "Testrealm"), 0o000)
	for _, tool := range []string{"wow_characters", "wow_addon"} {
		args := obj{"name": "TestAddon"}
		if tool == "wow_characters" {
			args = obj{}
		}
		if _, e := call(t, cs, tool, args); e == "" {
			t.Errorf("%s hid an unreadable realm folder", tool)
		}
	}
	if _, e := call(t, cs, "wow_addon_set_enabled", obj{"addons": []string{"TestAddon"}, "enabled": true, "all_characters": true}); e == "" {
		t.Error("wow_addon_set_enabled hid an unreadable realm folder")
	}
	chmod(t, acct(root, "Testrealm"), 0o755)
	// An unreadable folder inside an addon is skipped by the file count, not fatal.
	chmod(t, addonsDir(root, "TestAddon", "locales"), 0o000)
	if r := mustCall(t, cs, "wow_addon", obj{"name": "TestAddon"}); r["file_count"] == nil {
		t.Errorf("wow_addon = %v", r)
	}
	chmod(t, addonsDir(root, "TestAddon", "locales"), 0o755)
	chmod(t, addonsDir(root), 0o000)
	if _, e := call(t, cs, "wow_addons", obj{}); e == "" {
		t.Error("wow_addons hid an unreadable AddOns folder")
	}
	chmod(t, addonsDir(root), 0o755)
	if _, e := call(t, cs, "wow_addons", obj{"character": "Nobody"}); !strings.Contains(e, "no character") {
		t.Errorf("wow_addons unknown character: %q", e)
	}
	txt := acct(root, "Testrealm", "Testchar", "AddOns.txt")
	if err := os.Remove(txt); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(txt, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, e := call(t, cs, "wow_addons", obj{"character": "Testchar", "realm": "Testrealm"}); e == "" {
		t.Error("wow_addons hid an unreadable AddOns.txt")
	}
}

func TestWritesThatCannotBeSaved(t *testing.T) {
	skipIfRoot(t)
	root := fixtureCopy(t)
	cs := start(t, Options{Root: root, AllowRunning: true})
	// A read-only folder lets the file be read but not backed up or replaced.
	chmod(t, acct(root, "Testrealm", "Testchar"), 0o500)
	if _, e := call(t, cs, "wow_addon_set_enabled", obj{"addons": []string{"OldAddon"}, "enabled": true, "character": "Testchar", "realm": "Testrealm"}); !strings.Contains(e, "write") {
		t.Errorf("set_enabled: %q", e)
	}
	chmod(t, filepath.Join(root, retailDir, "WTF"), 0o500)
	if _, e := call(t, cs, "wow_cvar_set", obj{"name": "gxMaximize", "value": "0"}); !strings.Contains(e, "write") {
		t.Errorf("cvar_set: %q", e)
	}
	chmod(t, acct(root, "SavedVariables"), 0o500)
	if _, e := call(t, cs, "wow_saved_variable_set", obj{"addon": "TestAddon", "path": "TestAddonGlobal", "value_json": "7"}); !strings.Contains(e, "write") {
		t.Errorf("saved_variable_set: %q", e)
	}
}

func TestGuardWriteChecksTheRunningClient(t *testing.T) {
	root := fixtureCopy(t)
	set := obj{"name": "gxMaximize", "value": "0"}

	fakePS(t, `echo "/usr/bin/bash"; echo "wine /games/_retail_/Wow.exe"`)
	cs := start(t, Options{Root: root})
	_, e := call(t, cs, "wow_cvar_set", set)
	if !strings.Contains(e, "a WoW client is running") || !strings.Contains(e, "Wow.exe") {
		t.Errorf("running client: %q", e)
	}
	if _, e := call(t, cs, "wow_cvar_set", obj{"name": "gxMaximize", "value": "0", "force": true}); e != "" {
		t.Errorf("force=true was refused: %q", e)
	}

	fakePS(t, `echo "/usr/bin/bash"`)
	cs = start(t, Options{Root: root})
	if _, e := call(t, cs, "wow_cvar_set", obj{"name": "gxMaximize", "value": "1"}); e != "" {
		t.Errorf("no client running but the write was refused: %q", e)
	}

	// If the process list cannot be read, the write goes ahead (the backup still protects the file).
	fakePS(t, "")
	cs = start(t, Options{Root: root})
	if _, e := call(t, cs, "wow_cvar_set", obj{"name": "gxMaximize", "value": "0"}); e != "" {
		t.Errorf("unknown running state blocked the write: %q", e)
	}
}
