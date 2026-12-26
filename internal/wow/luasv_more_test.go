package wow

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLuaRejectsMalformedInput(t *testing.T) {
	cases := map[string]struct{ src, want string }{
		"unterminated long comment":       {"--[[ never closed", "unterminated long bracket"},
		"unterminated long comment after": {"a = 1\n--[==[ x ]=]", "unterminated long bracket"},
		"unterminated long string":        {"a = [[abc", "unterminated long bracket"},
		"unexpected character":            {"a = @", "unexpected character"},
		"hex without digits":              {"a = 0x", "bad hex number"},
		"hex too large":                   {"a = 0xFFFFFFFFFFFFFFFFF", "bad hex number"},
		"two dots in a number":            {"a = 1.2.3", "bad number"},
		"newline in string":               {"a = \"x\ny\"", "newline in string"},
		"unterminated string":             {"a = \"abc", "unterminated string"},
		"unterminated escape":             {"a = \"abc\\", "unterminated escape"},
		"short hex escape":                {"a = \"\\x4", "short \\x escape"},
		"bad hex escape":                  {"a = \"\\xZZ\"", "bad \\x escape"},
		"decimal escape too big":          {"a = \"\\300\"", "decimal escape out of range"},
		"no variable name":                {"= 1", "expected a variable name"},
		"error after a statement":         {"a = 1\n@", "unexpected character"},
		"error after a name":              {"a @", "unexpected character"},
		"missing equals":                  {"a 1", "expected '='"},
		"bare identifier value":           {"a = b", "unexpected identifier"},
		"error after minus":               {"a = -@", "unexpected character"},
		"minus then string":               {"a = - \"s\"", "expected a number after '-'"},
		"error after negative number":     {"a = -1 @", "unexpected character"},
		"error after number":              {"a = 1 @", "unexpected character"},
		"error after slash":               {"a = 1/@", "unexpected character"},
		"slash then string":               {"a = 1/\"x\"", "expected a number after '/'"},
		"unexpected token":                {"a = ]", "unexpected token"},
		"error in a key":                  {"a = {[@] = 1}", "unexpected character"},
		"nil key":                         {"a = {[nil] = 1}", "nil table key"},
		"error after a key":               {"a = {[1 @", "unexpected character"},
		"missing close bracket":           {"a = {[1 2] = 3}", "expected ']'"},
		"error after the bracket":         {"a = {[1] @", "unexpected character"},
		"missing equals after key":        {"a = {[1] 2}", "expected '=' after table key"},
		"error in a keyed value":          {"a = {[1] = @}", "unexpected character"},
		"error after a field name":        {"a = {b @", "unexpected character"},
		"error in a named value":          {"a = {b = @}", "unexpected character"},
		"unknown identifier in a table":   {"a = {foo}", "unexpected identifier"},
		"error in a positional value":     {"a = {-@}", "unexpected character"},
		"unterminated table":              {"a = {1, 2", "unexpected token"},
		"error between entries":           {"a = {1 @", "unexpected character"},
		"error after a string key":        {"a = {[\"k\" @", "unexpected character"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseLua([]byte(c.src))
			if err == nil {
				t.Fatalf("accepted %q", c.src)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestParseLuaStringEscapesAndBrackets(t *testing.T) {
	src := "a = \"\\n\\r\\t\\a\\b\\f\\v\\\\\\\"\\'\\|\\q\"\n" +
		"b = 'x\\\ny'\n" + // backslash-newline
		"c = \"\\x41\\65\\066\"\n" +
		"d = \"p\\z   \n   q\"\n" +
		"e = [==[\nlong ]] still ]==]\n" +
		"f = [[\r\nwin]]\n" +
		"--[==[ comment ]==] g = 1 -- trailing\n" +
		"h = --[x not a long comment\n 2\n" +
		"i = [=x\n"
	_, err := ParseLua([]byte(src))
	if err == nil {
		t.Fatal("the dangling '[=x' should be an error")
	}
	src = strings.TrimSuffix(src, "i = [=x\n")
	sv, err := ParseLua([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"a": "\n\r\t\a\b\f\v\\\"'|q",
		"b": "x\ny",
		"c": "AAB",
		"d": "pq",
		"e": "long ]] still ",
		"f": "win",
		"g": float64(1),
		"h": float64(2),
	}
	for name, w := range want {
		got, ok := sv.Get(name)
		if !ok || got != w {
			t.Errorf("%s = %#v (found %v), want %#v", name, got, ok, w)
		}
	}
}

func TestParseLuaValuesAndTables(t *testing.T) {
	sv, err := ParseLua([]byte("a = false; b = nil;; c = -1/0\nd = 0/0\ne = {true, false, nil, 1, \"s\", f = 2, [\"g\"] = 3; [true] = 4}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := sv.Get("a"); v != false {
		t.Errorf("a = %v", v)
	}
	if v, ok := sv.Get("b"); !ok || v != nil {
		t.Errorf("b = %v (found %v)", v, ok)
	}
	if v, _ := sv.Get("c"); !math.IsInf(v.(float64), -1) {
		t.Errorf("c = %v", v)
	}
	if v, _ := sv.Get("d"); !math.IsNaN(v.(float64)) {
		t.Errorf("d = %v", v)
	}
	e, _ := sv.Get("e")
	tbl := e.(*LuaTable)
	if len(tbl.Entries) != 8 || tbl.Entries[0].Key != float64(1) || tbl.Entries[0].Value != true || tbl.Entries[5].Key != "f" {
		t.Errorf("table = %#v", tbl.Entries)
	}
	out := string(sv.Bytes())
	for _, want := range []string{"a = false", "[true] = 4", "[\"f\"] = 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestWriteLuaOddValues(t *testing.T) {
	sv := &SavedVariables{Vars: []LuaVar{
		{Name: "a", Value: false},
		{Name: "b", Value: struct{ X int }{3}},
		{Name: "c", Value: &LuaTable{Entries: []LuaEntry{{Key: false, Value: 1.0}, {Key: struct{}{}, Value: 2.0}}}},
	}}
	out := string(sv.Bytes())
	for _, want := range []string{"a = false", "b = \"{3}\"", "[false] = 1", "[\"{}\"] = 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if got := KeyString(false); got != "false" {
		t.Errorf("KeyString(false) = %q", got)
	}
	if got := KeyString(nil); got != "<nil>" {
		t.Errorf("KeyString(nil) = %q", got)
	}
}

func TestQuoteLuaControlAndInvalidBytes(t *testing.T) {
	got := QuoteLua("a\x01b\x7fc\x80d\u00e9")
	want := `"a\001b\127c\128d` + "\u00e9" + `"`
	if got != want {
		t.Errorf("QuoteLua = %s, want %s", got, want)
	}
	// What we write, we can read back.
	sv, err := ParseLua([]byte("x = " + got))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := sv.Get("x"); v != "a\x01b\x7fc\x80d\u00e9" {
		t.Errorf("round trip = %q", v)
	}
}

func TestLoadAndSaveSavedVariablesFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadSavedVariables(filepath.Join(dir, "missing.lua")); err == nil {
		t.Error("missing file accepted")
	}
	bad := filepath.Join(dir, "bad.lua")
	if err := os.WriteFile(bad, []byte("a = @"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSavedVariables(bad); err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("err = %v, want the path in the message", err)
	}
	good := filepath.Join(dir, "good.lua")
	if err := os.WriteFile(good, []byte("A = {\n\t[\"x\"] = 1,\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sv, err := LoadSavedVariables(good)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sv.SetPath([]string{"A", "y"}, 2.0); err != nil {
		t.Fatal(err)
	}
	if _, err := sv.Save(); err != nil {
		t.Fatal(err)
	}
	back, err := LoadSavedVariables(good)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := back.Lookup([]string{"A", "y"}); !ok || v != 2.0 {
		t.Errorf("saved value = %v (found %v)", v, ok)
	}
	sv.Vars = append(sv.Vars, LuaVar{Name: "bad name", Value: 1.0})
	if _, err := sv.Save(); err == nil {
		t.Error("Save accepted a variable name that is not an identifier")
	}
}

func TestFromJSONAndLuaToJSONEdges(t *testing.T) {
	if got := fromJSON(float64(2)); got != 2.0 {
		t.Errorf("float64 = %v", got)
	}
	if got := fromJSON(int(5)); got != "5" {
		t.Errorf("odd type = %#v", got)
	}
	v, err := JSONToLua([]byte(`1e999`))
	if err != nil || v != "1e999" {
		t.Errorf("huge number = %#v, %v", v, err)
	}
	if _, err := JSONToLua([]byte(`{"a":1} {"b":2}`)); err == nil {
		t.Error("trailing JSON accepted")
	}
	if _, err := JSONToLua([]byte(`{`)); err == nil {
		t.Error("broken JSON accepted")
	}
	if got := LuaToJSON(math.Inf(-1), -1); got != "-inf" {
		t.Errorf("-inf = %v", got)
	}
}

func TestPathLookupAndEdit(t *testing.T) {
	sv, err := ParseLua([]byte("A = {\n\t[\"x\"] = {\n\t\t[\"y\"] = 1,\n\t},\n\t[\"s\"] = \"str\",\n}\nN = nil\nS = \"text\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sv.Lookup(nil); ok {
		t.Error("empty path found something")
	}
	if _, ok := sv.Lookup([]string{"nope"}); ok {
		t.Error("missing variable found")
	}
	if _, ok := sv.Lookup([]string{"S", "x"}); ok {
		t.Error("descended into a string")
	}
	if _, ok := sv.Lookup([]string{"A", "missing"}); ok {
		t.Error("missing key found")
	}

	prev, existed, err := sv.SetPath([]string{"S"}, "new")
	if err != nil || !existed || prev != "text" {
		t.Errorf("overwrite top level = %v, %v, %v", prev, existed, err)
	}
	if _, _, err := sv.SetPath([]string{"N", "a", "b"}, 1.0); err != nil {
		t.Errorf("setting under nil: %v", err)
	}
	if v, ok := sv.Lookup([]string{"N", "a", "b"}); !ok || v != 1.0 {
		t.Errorf("N.a.b = %v (%v)", v, ok)
	}
	if _, _, err := sv.SetPath([]string{"S", "x"}, 1.0); err == nil || !strings.Contains(err.Error(), "not a table") {
		t.Errorf("err = %v, want 'not a table'", err)
	}
	if _, _, err := sv.SetPath([]string{"A", "s", "z"}, 1.0); err == nil || !strings.Contains(err.Error(), "A.s is a string") {
		t.Errorf("err = %v, want A.s is a string", err)
	}
	if _, _, err := sv.SetPath([]string{"A", "new", "deep", "7"}, 1.0); err != nil {
		t.Errorf("creating intermediates: %v", err)
	}
	if v, ok := sv.Lookup([]string{"A", "new", "deep", "7"}); !ok || v != 1.0 {
		t.Errorf("deep value = %v (%v)", v, ok)
	}
	if _, _, err := sv.SetPath([]string{"A", "x", "y2"}, 5.0); err != nil {
		t.Errorf("setting inside an existing table: %v", err)
	}
	if _, _, err := sv.SetPath(nil, 1.0); err == nil {
		t.Error("empty path accepted by SetPath")
	}

	if _, _, err := sv.DeletePath(nil); err == nil {
		t.Error("empty path accepted by DeletePath")
	}
	for _, p := range [][]string{{"nope"}, {"S", "x"}, {"A", "missing", "k"}, {"A", "s", "k"}, {"A", "missing"}} {
		if _, existed, err := sv.DeletePath(p); existed || err != nil {
			t.Errorf("DeletePath(%v) = existed %v, err %v", p, existed, err)
		}
	}
	if prev, existed, _ := sv.DeletePath([]string{"A", "x", "y"}); !existed || prev != 1.0 {
		t.Errorf("delete nested = %v, %v", prev, existed)
	}
	if _, existed, _ := sv.DeletePath([]string{"S"}); !existed {
		t.Error("delete top level reported nothing")
	}
}

func TestLuaTypeNames(t *testing.T) {
	cases := map[string]any{"nil": nil, "boolean": true, "number": 1.0, "string": "s", "table": &LuaTable{}, "int": 3}
	for want, v := range cases {
		if got := luaTypeName(v); got != want {
			t.Errorf("luaTypeName(%#v) = %q, want %q", v, got, want)
		}
	}
}

func TestLongBracketOpenAtTheEnd(t *testing.T) {
	for _, src := range []string{"", "x", "[x", "[="} {
		lx := &lexer{src: []byte(src), pos: len(src)}
		if _, ok := lx.longBracketOpen(); ok {
			t.Errorf("%q: opened a long bracket at the end", src)
		}
		lx = &lexer{src: []byte(src)}
		if _, ok := lx.longBracketOpen(); ok {
			t.Errorf("%q: opened a long bracket", src)
		}
	}
}
