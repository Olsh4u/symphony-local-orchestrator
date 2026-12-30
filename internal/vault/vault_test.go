package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(s), 0600); e != nil {
		t.Fatal(e)
	}
}
func fixture(t *testing.T, allow bool) (*Vault, string) {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "Guide.md"), "Привет world\npassword: hidden-value\nMore text.")
	write(t, filepath.Join(root, ".hidden.md"), "world forbidden")
	write(t, filepath.Join(root, ".private", "ignored.md"), "world forbidden")
	write(t, filepath.Join(root, "notes.txt"), "world forbidden")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "Outside.md"), "world outside")
	if e := os.Symlink(filepath.Join(outside, "Outside.md"), filepath.Join(root, "link.md")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(root, "escaping")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(filepath.Join(root, "Guide.md"), filepath.Join(root, "inside.md")); e != nil {
		t.Fatal(e)
	}
	cfg := filepath.Join(t.TempDir(), "map.json")
	write(t, cfg, `{"handoffs":"Handoffs","tracks":{"demo":["Guide.md"]}}`)
	v, e := Open(root, cfg, allow)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { v.Close() })
	return v, root
}
func args(data string) map[string]json.RawMessage {
	var a map[string]json.RawMessage
	if e := json.Unmarshal([]byte(data), &a); e != nil {
		panic(e)
	}
	return a
}
func TestReadSearchAndUnicodePagination(t *testing.T) {
	v, _ := fixture(t, false)
	results, e := v.search("world")
	if e != nil || len(results) != 1 || results[0].Path != "Guide.md" {
		t.Fatal(results, e)
	}
	if strings.Contains(results[0].Snippet, "hidden-value") || !strings.Contains(results[0].Snippet, "[REDACTED]") {
		t.Fatal("secret leaked or redaction absent")
	}
	results, e = v.search("hidden-value")
	if e != nil || len(results) != 0 {
		t.Fatal("search discloses redacted text", results, e)
	}
	var b strings.Builder
	for offset := 0; ; {
		p, e := v.read("Guide.md", offset, 3)
		if e != nil {
			t.Fatal(e)
		}
		b.WriteString(p.Content)
		if p.NextOffset == nil {
			break
		}
		offset = *p.NextOffset
	}
	if b.String() != "Привет world\npassword: [REDACTED]\nMore text." {
		t.Fatalf("bad paginated read %q", b.String())
	}
	c, e := v.context("demo")
	if e != nil || len(c.Canonical) != 1 || len(c.Recent) != 0 {
		t.Fatal(c, e)
	}
}
func TestExcludedPaths(t *testing.T) {
	v, _ := fixture(t, false)
	for _, p := range []string{"../Outside.md", "/etc/hosts", "link.md", "inside.md", "escaping/Outside.md", ".hidden.md", ".private/ignored.md", "notes.txt", "./Guide.md", "notes/../Guide.md", "\\Guide.md", "Guide.md\x00"} {
		if _, e := v.read(p, 0, 10); e == nil {
			t.Fatalf("unsafe path accepted: %q", p)
		}
	}
	if _, e := v.read("Guide.md", -1, 10); e == nil {
		t.Fatal("negative offset")
	}
	if _, e := v.read("Guide.md", 0, MaxRead+1); e == nil {
		t.Fatal("oversized page")
	}
}
func TestAppendOnlyAndRoles(t *testing.T) {
	v, root := fixture(t, true)
	a := args(`{"track":"demo","task":"test","title":"Test","summary":"Verified local test"}`)
	dest, e := v.remember(a)
	if e != nil {
		t.Fatal(e)
	}
	second, e := v.remember(a)
	if e != nil || second == dest {
		t.Fatal(second, e)
	}
	b, e := os.ReadFile(filepath.Join(root, dest))
	if e != nil || !strings.Contains(string(b), "Verified local test") {
		t.Fatal(string(b), e)
	}
	c, e := v.context("demo")
	if e != nil || len(c.Recent) != 2 {
		t.Fatal(c, e)
	}
	if _, e = v.remember(args(`{"track":"demo","task":"test","title":"Test","summary":"пароль: скрытый"}`)); e == nil {
		t.Fatal("credential-bearing summary accepted")
	}
	readOnly, _ := fixture(t, false)
	if _, e = readOnly.remember(a); e == nil {
		t.Fatal("read-only role wrote handoff")
	}
	for _, tool := range readOnly.tools() {
		if tool["name"] == "remember" {
			t.Fatal("read-only role advertised writer")
		}
	}
	cfg := filepath.Join(t.TempDir(), "map.json")
	write(t, cfg, `{"handoffs":"escaping","tracks":{"demo":[]}}`)
	unsafe, e := Open(root, cfg, true)
	if e != nil {
		t.Fatal(e)
	}
	defer unsafe.Close()
	if _, e = unsafe.remember(a); e == nil {
		t.Fatal("symlink handoff escaped")
	}
}
func TestInvalidMapping(t *testing.T) {
	for _, s := range []string{`{"handoffs":"../outside","tracks":{"demo":[]}}`, `{"tracks":{"../bad":[]}}`, `{"tracks":{"demo":["../secret.md"]}}`, `{"tracks":{"demo":["file.txt"]}}`} {
		p := filepath.Join(t.TempDir(), "mapping.json")
		write(t, p, s)
		if v, e := Open(t.TempDir(), p, false); e == nil {
			v.Close()
			t.Fatal("unsafe mapping accepted")
		}
	}
}
func TestProtocol(t *testing.T) {
	v, _ := fixture(t, true)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"list","method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"read","arguments":{"path":"Guide.md","limit":4}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read","arguments":{"path":"../outside.md"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"nonexistent"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"missing-method"}`,
		`not-json`,
		`{"jsonrpc":"2.0","id":7,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":8,"method":"initialize","params":{"protocolVersion":"unsupported"}}`,
	}, "\n") + "\n"
	var out strings.Builder
	if e := v.Serve(strings.NewReader(input), &out); e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 {
		t.Fatal("notification got reply or message lost", out.String())
	}
	var replies []map[string]any
	for _, line := range lines {
		var r map[string]any
		if e := json.Unmarshal([]byte(line), &r); e != nil {
			t.Fatal(e, line)
		}
		replies = append(replies, r)
	}
	val := func(i int) map[string]any { return replies[i]["result"].(map[string]any) }
	code := func(i int) float64 { return replies[i]["error"].(map[string]any)["code"].(float64) }
	if val(0)["protocolVersion"] != "2025-11-25" || replies[1]["id"] != "list" || len(val(1)["tools"].([]any)) != 4 || val(2)["isError"] != false || val(3)["isError"] != true || code(4) != -32602 || code(5) != -32601 || code(6) != -32700 || val(8)["protocolVersion"] != "2025-11-25" {
		t.Fatal(out.String())
	}
	ro, _ := fixture(t, false)
	if r := ro.handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"remember"}}`)); r["error"] == nil {
		t.Fatal("read-only protocol allowed writer")
	}
}
