package wow

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("file permission checks do not apply to root")
	}
}

// fakeBin puts executable shell scripts first on PATH for the test.
func fakeBin(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func TestValidateRelPathAndNameRejects(t *testing.T) {
	for _, s := range []string{"", "  ", "/etc/passwd", `\share\x`, "a/../b", `a\..\b`, ".."} {
		if err := ValidateRelPath("path", s); err == nil {
			t.Errorf("ValidateRelPath(%q) accepted", s)
		}
	}
	for _, s := range []string{"a", "a/b.lua", `a\b`, "a..b/c", "./a"} {
		if err := ValidateRelPath("path", s); err != nil {
			t.Errorf("ValidateRelPath(%q) = %v", s, err)
		}
	}
}

func TestAddonsTxtOddLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AddOns.txt")
	writeFile(t, path, "# comment\r\n: enabled\r\nplain line\r\nNoState: maybe\r\nGood: DISABLED\r\n")
	a, err := LoadAddonsTxt(path)
	if err != nil {
		t.Fatal(err)
	}
	if en, listed := a.Get("good"); !listed || en {
		t.Errorf("Good = %v, %v", en, listed)
	}
	if _, listed := a.Get("NoState"); listed {
		t.Error("a line with an unknown state counts as listed")
	}
	out := string(a.Bytes())
	for _, want := range []string{"# comment\r\n", ": enabled\r\n", "plain line\r\n", "NoState: maybe\r\n", "Good: disabled\r\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q: %q", want, out)
		}
	}
	// A directory where the file should be is a read error, not an empty file.
	if _, err := LoadAddonsTxt(dir); err == nil {
		t.Error("directory accepted as AddOns.txt")
	}
}

func TestParseBindingsAndMacrosEdges(t *testing.T) {
	dir := t.TempDir()
	if _, err := ParseBindings(filepath.Join(dir, "none")); err == nil {
		t.Error("missing bindings file accepted")
	}
	if _, err := ParseMacros(filepath.Join(dir, "none")); err == nil {
		t.Error("missing macros file accepted")
	}
	bp := filepath.Join(dir, "bindings-cache.wtf")
	writeFile(t, bp, "\nbindingset 2\nbindingset\nbind\nbind K\nBIND F1 ACTIONBUTTON1 extra\nother x\n")
	b, err := ParseBindings(bp)
	if err != nil {
		t.Fatal(err)
	}
	if b.BindingSet != "2" || len(b.Bindings) != 1 || b.Bindings[0].Command != "ACTIONBUTTON1 extra" {
		t.Errorf("bindings = %+v", b)
	}
	mp := filepath.Join(dir, "macros-cache.txt")
	writeFile(t, mp, "stray line\nMACRO 1\nbody one\nMACRO 2 Plain Icon Name\nbody two\nline two\nEND\nEND\nMACRO 3 \"Quoted Name\" INV_Misc\nunfinished body\n")
	ms, err := ParseMacros(mp)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 3 {
		t.Fatalf("macros = %+v", ms)
	}
	if ms[0].ID != "1" || ms[0].Body != "body one" || ms[0].Name != "" {
		t.Errorf("macro 1 = %+v", ms[0])
	}
	if ms[1].Name != "Plain" || ms[1].Icon != "Icon Name" || ms[1].Body != "body two\nline two" {
		t.Errorf("macro 2 = %+v", ms[1])
	}
	if ms[2].Name != "Quoted Name" || ms[2].Icon != "INV_Misc" || ms[2].Body != "unfinished body" {
		t.Errorf("macro 3 = %+v", ms[2])
	}
}

// buildAccounts lays out WTF/Account/<acc>/<realm>/<char> under a retail flavor.
func buildAccounts(t *testing.T, accounts map[string][]string) *Flavor {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "_retail_", "Interface", "AddOns", ".keep"), "")
	for acc, chars := range accounts {
		writeFile(t, filepath.Join(root, "_retail_", "WTF", "Account", acc, "SavedVariables", "Shared.lua"), "X = 1\n")
		for _, c := range chars {
			writeFile(t, filepath.Join(root, "_retail_", "WTF", "Account", acc, c, "AddOns.txt"), "")
		}
	}
	inst, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return &inst.Flavors[0]
}

func TestResolveAccountAndCharacterErrors(t *testing.T) {
	none := buildAccounts(t, nil)
	if accs, err := none.Accounts(); err != nil || len(accs) != 0 {
		t.Errorf("no accounts = %v, %v", accs, err)
	}
	if _, err := none.ResolveAccount(""); err == nil || !strings.Contains(err.Error(), "no accounts under") {
		t.Errorf("err = %v", err)
	}
	if cs, err := none.AllCharacters(); err != nil || len(cs) != 0 {
		t.Errorf("AllCharacters = %v, %v", cs, err)
	}

	fl := buildAccounts(t, map[string][]string{
		"ACC1": {"Realm-A/Alice", "Realm-A/Bob", "Realm-B/Bob"},
		"ACC2": {"Realm-A/Carol-Boiz"},
	})
	// Accounts is sorted and AllCharacters flattens it.
	accs, err := fl.Accounts()
	if err != nil || len(accs) != 2 || accs[0].Name != "ACC1" {
		t.Fatalf("accounts = %+v, %v", accs, err)
	}
	if cs, _ := fl.AllCharacters(); len(cs) != 4 {
		t.Errorf("AllCharacters = %d, want 4", len(cs))
	}
	if _, err := fl.ResolveAccount(""); err == nil || !strings.Contains(err.Error(), "several accounts exist") {
		t.Errorf("err = %v", err)
	}
	if _, err := fl.ResolveAccount("../x"); err == nil {
		t.Error("account with .. accepted")
	}
	if _, err := fl.ResolveAccount("nope"); err == nil || !strings.Contains(err.Error(), "have: ACC1, ACC2") {
		t.Errorf("err = %v", err)
	}
	if acc, err := fl.ResolveAccount("acc2"); err != nil || acc.Name != "ACC2" {
		t.Errorf("case-insensitive account = %v, %v", acc, err)
	}

	bad := []struct{ account, realm, name, want string }{
		{"", "", "../x", "must not contain"},
		{"a/b", "", "Bob", "must not contain"},
		{"", "r/s", "Bob", "must not contain"},
		{"", "", "Bob", "ambiguous"},
		{"", "", "Nobody", "no character"},
		{"ACC1", "NoRealm", "Bob", "no character"},
	}
	for _, c := range bad {
		if _, err := fl.ResolveCharacter(c.account, c.realm, c.name); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("ResolveCharacter(%q,%q,%q) = %v, want %q", c.account, c.realm, c.name, err, c.want)
		}
	}
	if c, err := fl.ResolveCharacter("ACC1", "Realm-B", "bob"); err != nil || c.Realm != "Realm-B" {
		t.Errorf("exact = %v, %v", c, err)
	}
	if c, err := fl.ResolveCharacter("", "", "Carol"); err != nil || c.Name != "Carol-Boiz" {
		t.Errorf("first-name match = %v, %v", c, err)
	}
	if got := (&Character{Dir: "/x"}).ConfigCachePath(); got != filepath.Join("/x", "config-cache.wtf") {
		t.Errorf("ConfigCachePath = %q", got)
	}
}

func TestAccountsReadErrors(t *testing.T) {
	skipIfRoot(t)
	fl := buildAccounts(t, map[string][]string{"ACC1": {"Realm-A/Alice"}})
	// An unreadable realm folder fails the whole listing instead of hiding characters.
	realm := filepath.Join(fl.AccountsDir(), "ACC1", "Realm-A")
	if err := os.Chmod(realm, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(realm, 0o755) })
	if _, err := fl.Accounts(); err == nil {
		t.Error("unreadable realm folder not reported")
	}
	if _, err := fl.AllCharacters(); err == nil {
		t.Error("AllCharacters hid the error")
	}
	if _, err := fl.ResolveAccount(""); err == nil {
		t.Error("ResolveAccount hid the error")
	}
	if _, err := fl.ResolveCharacter("", "", "Alice"); err == nil {
		t.Error("ResolveCharacter hid the error")
	}
	if err := os.Chmod(realm, 0o755); err != nil {
		t.Fatal(err)
	}
	acc := filepath.Join(fl.AccountsDir(), "ACC1")
	if err := os.Chmod(acc, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(acc, 0o755) })
	if _, err := fl.Accounts(); err == nil {
		t.Error("unreadable account folder not reported")
	}
	if err := os.Chmod(acc, 0o755); err != nil {
		t.Fatal(err)
	}
	accounts := fl.AccountsDir()
	if err := os.Chmod(accounts, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(accounts, 0o755) })
	if _, err := fl.Accounts(); err == nil {
		t.Error("unreadable Account folder not reported")
	}
}

func TestCharacterHelpersOnMissingFolders(t *testing.T) {
	if n := countLua(filepath.Join(t.TempDir(), "absent")); n != 0 {
		t.Errorf("countLua = %d", n)
	}
	if got := newestMod(filepath.Join(t.TempDir(), "absent")); !got.IsZero() {
		t.Errorf("newestMod = %v", got)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "x")
	if got := newestMod(dir); got.IsZero() || time.Since(got) > time.Hour {
		t.Errorf("newestMod = %v", got)
	}
}

func TestWriteFileSafelyFailures(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plain")
	writeFile(t, file, "x")
	// The parent is a file, so the folder cannot be created.
	if _, err := WriteFileSafely(filepath.Join(file, "child", "f.lua"), []byte("x")); err == nil {
		t.Error("write under a file accepted")
	}

	t.Run("temp file cannot be created", func(t *testing.T) {
		saved := createTemp
		defer func() { createTemp = saved }()
		createTemp = func(string, string) (*os.File, error) { return nil, errors.New("no temp") }
		if _, err := WriteFileSafely(filepath.Join(dir, "new.lua"), []byte("x")); err == nil || !strings.Contains(err.Error(), "no temp") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("temp file cannot be written", func(t *testing.T) {
		saved := createTemp
		defer func() { createTemp = saved }()
		createTemp = func(d, p string) (*os.File, error) {
			f, err := os.CreateTemp(d, p)
			if err != nil {
				return nil, err
			}
			name := f.Name()
			_ = f.Close()
			return os.Open(name) // read-only: Write fails
		}
		target := filepath.Join(dir, "w.lua")
		if _, err := WriteFileSafely(target, []byte("x")); err == nil {
			t.Error("write error not reported")
		}
		if _, err := os.Stat(target); err == nil {
			t.Error("a failed write left the target behind")
		}
		left, _ := filepath.Glob(filepath.Join(dir, ".wow-mcp-*.tmp"))
		if len(left) != 0 {
			t.Errorf("temp files left behind: %v", left)
		}
	})
	t.Run("rename fails", func(t *testing.T) {
		saved := renameFile
		defer func() { renameFile = saved }()
		renameFile = func(string, string) error { return errors.New("no rename") }
		target := filepath.Join(dir, "r.lua")
		if _, err := WriteFileSafely(target, []byte("x")); err == nil || !strings.Contains(err.Error(), "no rename") {
			t.Errorf("err = %v", err)
		}
		left, _ := filepath.Glob(filepath.Join(dir, ".wow-mcp-*.tmp"))
		if len(left) != 0 {
			t.Errorf("temp files left behind: %v", left)
		}
	})
	t.Run("unreadable existing file", func(t *testing.T) {
		skipIfRoot(t)
		p := filepath.Join(dir, "secret.lua")
		writeFile(t, p, "x")
		if err := os.Chmod(p, 0o200); err != nil {
			t.Fatal(err)
		}
		if _, err := WriteFileSafely(p, []byte("y")); err == nil || !strings.Contains(err.Error(), "for backup") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("backup cannot be written", func(t *testing.T) {
		skipIfRoot(t)
		ro := filepath.Join(dir, "ro")
		writeFile(t, filepath.Join(ro, "f.lua"), "x")
		if err := os.Chmod(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })
		if _, err := WriteFileSafely(filepath.Join(ro, "f.lua"), []byte("y")); err == nil || !strings.Contains(err.Error(), "write backup") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("stat fails for another reason", func(t *testing.T) {
		skipIfRoot(t)
		locked := filepath.Join(dir, "locked")
		if err := os.MkdirAll(locked, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		if _, err := WriteFileSafely(filepath.Join(locked, "f.lua"), []byte("y")); err == nil {
			t.Error("stat error not reported")
		}
	})
}

func TestListBackupsBadPattern(t *testing.T) {
	if _, err := ListBackups("[unclosed"); err == nil {
		t.Error("bad glob pattern accepted")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "f.lua")
	for _, ts := range []string{"20260101T000000.000Z", "20260102T000000.000Z"} {
		writeFile(t, fmt.Sprintf("%s.%s%s", p, ts, BackupSuffix), "x")
	}
	got, err := ListBackups(p)
	if err != nil || len(got) != 2 || !strings.Contains(got[0], "20260102") {
		t.Errorf("ListBackups = %v, %v (want newest first)", got, err)
	}
}

func TestInstallEdges(t *testing.T) {
	dir := t.TempDir()
	if IsRoot(filepath.Join(dir, "absent")) {
		t.Error("absent folder is a root")
	}
	writeFile(t, filepath.Join(dir, ".build.info"), "")
	if !IsRoot(dir) {
		t.Error(".build.info alone should make a root")
	}
	if _, err := Open(filepath.Join(dir, "absent")); err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("err = %v", err)
	}
	// A root marked by .build.info that holds no client folders.
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "contains no client folders") {
		t.Errorf("err = %v", err)
	}
	fl := &Flavor{Path: "/x/_retail_"}
	if got := fl.ConfigWTF(); got != filepath.Join("/x/_retail_", "WTF", "Config.wtf") {
		t.Errorf("ConfigWTF = %q", got)
	}
}

func TestInstallScanSkipsNonFlavorFolders(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "_retail_", "Interface", "AddOns", ".keep"), "")
	writeFile(t, filepath.Join(root, "_empty_", ".keep"), "")
	writeFile(t, filepath.Join(root, "_file_"), "x")
	writeFile(t, filepath.Join(root, "Data", ".keep"), "")
	inst, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(inst.Flavors) != 1 || inst.Flavors[0].Name != "retail" {
		t.Errorf("flavors = %+v", inst.Flavors)
	}
	// With one flavor and no default, the empty name picks it.
	fl, err := inst.Flavor("", "")
	if err != nil || fl.Name != "retail" {
		t.Errorf("only flavor = %v, %v", fl, err)
	}
	// Two flavors and no retail: the empty name is an error listing the choices.
	two := t.TempDir()
	writeFile(t, filepath.Join(two, "_classic_", "Interface", "AddOns", ".keep"), "")
	writeFile(t, filepath.Join(two, "_classic_era_", "Interface", "AddOns", ".keep"), "")
	inst2, err := Open(two)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inst2.Flavor("", ""); err == nil || !strings.Contains(err.Error(), "installed: classic, classic_era") {
		t.Errorf("err = %v", err)
	}
}

func TestBuildInfoEdges(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct{ content, want string }{
		"missing":     {"", "no such file"},
		"header only": {"Product!STRING:0|Version!STRING:0\n", "no rows"},
		"no columns":  {"Foo!STRING:0|Bar!STRING:0\nx|y\n", "no Product/Version columns"},
		"no version":  {"Product!STRING:0\nwow\n", "no Product/Version columns"},
	}
	for name, c := range cases {
		p := filepath.Join(dir, name)
		if name != "missing" {
			writeFile(t, p, c.content)
		}
		if _, err := ParseBuildInfo(p); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	p := filepath.Join(dir, "ok")
	writeFile(t, p, "Branch!STRING:0|Product!STRING:0|Version!STRING:0\nus|wow|11.2.5.1\n\nshort\nus|wow_classic|1.15.7.2\n")
	rows, err := ParseBuildInfo(p)
	if err != nil || len(rows) != 2 || rows[1].Branch != "us" {
		t.Errorf("rows = %+v, %v", rows, err)
	}
	// A file without a Branch column still parses. (Its Branch value is not
	// asserted: see the bug note in the PR, it is read from column 0.)
	p2 := filepath.Join(dir, "nobranch")
	writeFile(t, p2, "Product!STRING:0|Version!STRING:0\nwow|1.2.3.4\n")
	rows, err = ParseBuildInfo(p2)
	if err != nil || len(rows) != 1 || rows[0].Version != "1.2.3.4" {
		t.Errorf("rows = %+v, %v", rows, err)
	}
	for _, v := range []string{"1.2", "a.b.c", "1.-2.3", "", "1.2.x"} {
		if got := InterfaceFromVersion(v); got != 0 {
			t.Errorf("InterfaceFromVersion(%q) = %d, want 0", v, got)
		}
	}
	// A root whose .build.info is broken still opens, without product data.
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".build.info"), "garbage")
	writeFile(t, filepath.Join(root, "_retail_", "Interface", "AddOns", ".keep"), "")
	inst, err := Open(root)
	if err != nil || inst.Flavors[0].Version != "" {
		t.Errorf("open with broken .build.info = %+v, %v", inst, err)
	}
}

func TestCandidatesAndDetect(t *testing.T) {
	if IsWSL() {
		t.Skip("WSL adds Windows drives to the search")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if _, err := Detect(""); err == nil || !strings.Contains(err.Error(), "no World of Warcraft install found") {
		t.Errorf("empty home: err = %v", err)
	}
	if got := Candidates(); len(got) != 0 {
		t.Errorf("Candidates = %v, want none", got)
	}

	// A candidate that exists but is not a WoW root.
	notRoot := filepath.Join(home, "Games", "World of Warcraft")
	if err := os.MkdirAll(notRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Detect(""); err == nil || !strings.Contains(err.Error(), "no WoW root among existing candidates") {
		t.Errorf("not a root: err = %v", err)
	}

	// A Wine prefix with a real install is found, once, and marked auto.
	root := filepath.Join(home, ".wine", "drive_c", "Program Files (x86)", "World of Warcraft")
	writeFile(t, filepath.Join(root, "_retail_", "Interface", "AddOns", ".keep"), "")
	steam := filepath.Join(home, ".steam", "steam", "steamapps", "compatdata", "123", "pfx", "drive_c", "World of Warcraft")
	if err := os.MkdirAll(steam, 0o755); err != nil {
		t.Fatal(err)
	}
	inst, err := Detect("")
	if err != nil {
		t.Fatal(err)
	}
	if inst.Root != root || inst.Source != "auto" {
		t.Errorf("detected %s (%s), want %s (auto)", inst.Root, inst.Source, root)
	}
	if got := Candidates(); len(got) != 3 {
		t.Errorf("Candidates = %v, want 3", got)
	}
}

func TestWoWRunningWithFakeProcessList(t *testing.T) {
	t.Run("a client is running", func(t *testing.T) {
		fakeBin(t, map[string]string{"ps": `echo "/usr/bin/bash"; echo "wine C:\\Program Files (x86)\\World of Warcraft\\_retail_\\Wow.exe -launcherlogin"`})
		running, detail, err := WoWRunning()
		if err != nil || !running || !strings.Contains(detail, "Wow.exe") {
			t.Errorf("= %v, %q, %v", running, detail, err)
		}
	})
	t.Run("no client", func(t *testing.T) {
		if IsWSL() {
			t.Skip("WSL also asks tasklist.exe")
		}
		fakeBin(t, map[string]string{"ps": `echo "/usr/bin/bash"; echo "WowUp.exe"`})
		running, detail, err := WoWRunning()
		if err != nil || running || detail != "" {
			t.Errorf("= %v, %q, %v", running, detail, err)
		}
	})
	t.Run("ps fails", func(t *testing.T) {
		fakeBin(t, map[string]string{})
		if _, _, err := WoWRunning(); err == nil {
			t.Error("a missing ps was reported as 'not running'")
		}
	})
	t.Run("inside WSL the Windows host is asked", func(t *testing.T) {
		t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
		fakeBin(t, map[string]string{"ps": `echo "/usr/bin/bash"`, "tasklist.exe": `echo '"WowClassic.exe","1234","Console","1","500,000 K"'`})
		running, detail, err := WoWRunning()
		if err != nil || !running || detail != "WowClassic.exe (Windows host)" {
			t.Errorf("= %v, %q, %v", running, detail, err)
		}
	})
	t.Run("inside WSL and the host shows no client", func(t *testing.T) {
		t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
		fakeBin(t, map[string]string{"ps": `echo "/usr/bin/bash"`, "tasklist.exe": `echo '"explorer.exe","1","Console","1","1 K"'`})
		running, _, err := WoWRunning()
		if err != nil || running {
			t.Errorf("= %v, %v", running, err)
		}
	})
	t.Run("inside WSL with interop off", func(t *testing.T) {
		t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
		fakeBin(t, map[string]string{"ps": `echo "/usr/bin/bash"`, "tasklist.exe": `exit 1`})
		_, _, err := WoWRunning()
		if err == nil || !strings.Contains(err.Error(), "interop disabled") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestIsWSLFromEnvironment(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WSL_INTEROP", "/run/WSL/1_interop")
	if !IsWSL() {
		t.Error("WSL_INTEROP should mean WSL")
	}
}

func TestParseTOCAndAddonEdges(t *testing.T) {
	dir := t.TempDir()
	if _, err := ParseTOC(filepath.Join(dir, "none.toc"), ""); err == nil {
		t.Error("missing toc accepted")
	}
	p := filepath.Join(dir, "A.toc")
	writeFile(t, p, "\ufeff## Title: |cffff0000A|r\n## NoColon\n## Title: ignored duplicate\n# plain comment\n\nfile.lua\n## Interface: 110205, x, 110207\n## DefaultState: Disabled\n")
	toc, err := ParseTOC(p, "")
	if err != nil {
		t.Fatal(err)
	}
	if toc.Title != "A" || len(toc.Files) != 1 || len(toc.Interface) != 2 || toc.DefaultState != "disabled" {
		t.Errorf("toc = %+v", toc)
	}

	if _, err := LoadAddon(filepath.Join(dir, "absent")); err == nil {
		t.Error("missing addon folder accepted")
	}
	// A .toc that is a directory is skipped; one that cannot be read is an error.
	skipIfRoot(t)
	addon := filepath.Join(dir, "Addon")
	writeFile(t, filepath.Join(addon, "Addon.toc"), "## Title: x\n")
	if err := os.Chmod(filepath.Join(addon, "Addon.toc"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAddon(addon); err == nil {
		t.Error("unreadable toc accepted")
	}
	fl := &Flavor{Path: filepath.Join(dir, "fl")}
	writeFile(t, filepath.Join(fl.AddOnsDir(), "Addon", "Addon.toc"), "")
	if err := os.Chmod(filepath.Join(fl.AddOnsDir(), "Addon", "Addon.toc"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := ListAddons(fl); err == nil || !strings.Contains(err.Error(), "addon Addon") {
		t.Errorf("ListAddons err = %v", err)
	}
	// Folders without a .toc, and plain files, are skipped.
	writeFile(t, filepath.Join(fl.AddOnsDir(), "Empty", "readme.txt"), "x")
	writeFile(t, filepath.Join(fl.AddOnsDir(), "file.txt"), "x")
	_ = os.Chmod(filepath.Join(fl.AddOnsDir(), "Addon", "Addon.toc"), 0o644)
	got, err := ListAddons(fl)
	if err != nil || len(got) != 1 || got[0].Name != "Addon" {
		t.Errorf("ListAddons = %v, %v", got, err)
	}
	if none, err := ListAddons(&Flavor{Path: filepath.Join(dir, "nowhere")}); err != nil || none != nil {
		t.Errorf("missing AddOns dir = %v, %v", none, err)
	}
	if _, err := FindAddon(fl, "../x"); err == nil {
		t.Error("addon name with .. accepted")
	}
	if _, err := FindAddon(&Flavor{Path: filepath.Join(dir, "nowhere")}, "Addon"); err == nil {
		t.Error("addon in a missing AddOns dir found")
	}
	if a, err := FindAddon(fl, "addon"); err != nil || a.Name != "Addon" {
		t.Errorf("case-insensitive find = %v, %v", a, err)
	}
	if _, err := FindAddon(fl, "Missing"); err == nil || !strings.Contains(err.Error(), "no addon") {
		t.Errorf("err = %v", err)
	}
}

func TestTOCForFallbacks(t *testing.T) {
	a := &Addon{TOCs: []*TOC{{Suffix: "Vanilla"}, {Suffix: "Mists"}}}
	if got := a.TOCFor("nothing"); got.Suffix != "Vanilla" {
		t.Errorf("last resort = %q", got.Suffix)
	}
	if (&Addon{}).TOCFor("retail") != nil {
		t.Error("addon without tocs returned one")
	}
}

func TestWTFConfigEdges(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadWTFConfig(dir); err == nil {
		t.Error("directory accepted as Config.wtf")
	}
	p := filepath.Join(dir, "Config.wtf")
	writeFile(t, p, "-- header\nSET a \"1\"\nnot a set line\n")
	c, err := LoadWTFConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Get("missing"); ok {
		t.Error("missing cvar found")
	}
	if len(c.All()) != 1 {
		t.Errorf("All = %v", c.All())
	}
	if _, existed := c.Unset("missing"); existed {
		t.Error("Unset of a missing cvar reported existed")
	}
	if got := string(c.Bytes()); got != "-- header\nSET a \"1\"\nnot a set line\n" {
		t.Errorf("Bytes = %q", got)
	}
}

func TestRealmNamesEdges(t *testing.T) {
	// No characters: nothing to match.
	acc := &Account{Dir: t.TempDir()}
	if got := acc.RealmNames(); got != nil {
		t.Errorf("RealmNames = %v", got)
	}
	if got := acc.savedVariablesStamp(); got != "" {
		t.Errorf("stamp of a missing folder = %q", got)
	}

	// Characters but no SavedVariables folder.
	acc2 := &Account{Dir: t.TempDir(), Realms: []Realm{{Name: "Folder", Characters: []Character{{Name: "Bob-Boiz", Realm: "Folder"}}}}}
	if got := acc2.scanRealmNames(); got != nil {
		t.Errorf("scan without SavedVariables = %v", got)
	}
	if got := acc2.RealmLabel("Folder"); got != "" {
		t.Errorf("RealmLabel = %q", got)
	}
	if _, ok := acc2.realmFolderFor("Nowhere"); ok {
		t.Error("unknown realm matched")
	}

	// A SavedVariables folder whose files give no usable match, a directory, and a non-lua file.
	sv := acc2.SavedVariablesDir()
	writeFile(t, filepath.Join(sv, "notes.txt"), "[\"Bob - Real Realm\"] = 1\n")
	writeFile(t, filepath.Join(sv, "A.lua"), "nothing here\n[\"Bob - Folder\"] = 1\n[\"Other - Real Realm\"] = 1\n[\"Bob - \"] = 1\n")
	if err := os.MkdirAll(filepath.Join(sv, "dir.lua"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := acc2.scanRealmNames(); got != nil {
		t.Errorf("scan with no matches = %v", got)
	}

	// Many distinct realm names for one character are capped; counts rank them.
	var sb strings.Builder
	for i := 0; i < realmScanMaxNames+5; i++ {
		fmt.Fprintf(&sb, "[\"Bob - Realm %02d\"] = 1\n", i)
	}
	writeFile(t, filepath.Join(sv, "B.lua"), sb.String())
	writeFile(t, filepath.Join(sv, "C.lua"), "[\"Bob - Realm 07\"] = 1\n")
	got := acc2.scanRealmNames()["Folder"]
	if len(got) != realmScanMaxNames || got[0] != "Realm 07" {
		t.Errorf("names = %v", got)
	}
	// An unreadable file is skipped, not fatal.
	if os.Geteuid() != 0 {
		unreadable := filepath.Join(sv, "D.lua")
		writeFile(t, unreadable, "[\"Bob - Hidden\"] = 1\n")
		if err := os.Chmod(unreadable, 0o000); err != nil {
			t.Fatal(err)
		}
		if got := acc2.scanRealmNames()["Folder"]; len(got) == 0 {
			t.Error("an unreadable file hid the others")
		}
	}
}

func TestMoreEdgesForCoverage(t *testing.T) {
	// Stray separators at the start of a table.
	if _, err := ParseLua([]byte("a = {,@}")); err == nil {
		t.Error("garbage after a separator accepted")
	}
	// A missing Config.wtf is an empty, writable config.
	c, err := LoadWTFConfig(filepath.Join(t.TempDir(), "Config.wtf"))
	if err != nil || c.Existed || len(c.All()) != 0 {
		t.Errorf("missing config = %+v, %v", c, err)
	}
	// Plain files next to character folders are not characters.
	fl := buildAccounts(t, map[string][]string{"ACC": {"Realm/Alice"}})
	writeFile(t, filepath.Join(fl.AccountsDir(), "ACC", "Realm", "notes.txt"), "x")
	cs, err := fl.AllCharacters()
	if err != nil || len(cs) != 1 {
		t.Errorf("characters = %v, %v", cs, err)
	}
}

func TestRealmScanSkipsHugeFiles(t *testing.T) {
	acc := &Account{Dir: t.TempDir(), Realms: []Realm{{Name: "Folder", Characters: []Character{{Name: "Bob-Boiz", Realm: "Folder"}}}}}
	huge := filepath.Join(acc.SavedVariablesDir(), "Huge.lua")
	writeFile(t, huge, "[\"Bob - Real Realm\"] = 1\n")
	if err := os.Truncate(huge, realmScanMaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if got := acc.scanRealmNames(); got != nil {
		t.Errorf("a file over the size cap was scanned: %v", got)
	}
}

func TestUnreadableFoldersAreReported(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".build.info"), "")
	if err := os.Chmod(root, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	if _, err := Open(root); err == nil {
		t.Error("Open hid an unreadable root")
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	fl := &Flavor{Path: filepath.Join(root, "_retail_")}
	if err := os.MkdirAll(fl.AddOnsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(fl.AddOnsDir(), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(fl.AddOnsDir(), 0o755) })
	if _, err := ListAddons(fl); err == nil {
		t.Error("ListAddons hid an unreadable AddOns folder")
	}
}
