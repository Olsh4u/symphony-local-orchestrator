package vault

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

type object = map[string]any
type toolResult struct {
	Content []object `json:"content"`
	IsError bool     `json:"isError"`
}

func result(value any, e error) toolResult {
	var s string
	if e != nil {
		s = e.Error()
	} else if t, ok := value.(string); ok {
		s = t
	} else {
		b, err := json.Marshal(value)
		if err != nil {
			return result(nil, err)
		}
		s = string(b)
	}
	return toolResult{[]object{{"type": "text", "text": s}}, e != nil}
}
func textArg(args map[string]json.RawMessage, key string, cap int) (string, error) {
	var value string
	if json.Unmarshal(args[key], &value) != nil || strings.TrimSpace(value) == "" || strings.ContainsRune(value, 0) || utf8.RuneCountInString(value) > cap {
		return "", fmt.Errorf("invalid %s", key)
	}
	return strings.TrimSpace(value), nil
}
func intArg(args map[string]json.RawMessage, key string, def int) (int, error) {
	raw, ok := args[key]
	if !ok {
		return def, nil
	}
	var n int
	if string(raw) == "null" || json.Unmarshal(raw, &n) != nil {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return n, nil
}
func (v *Vault) tools() []object {
	build := func(name, desc string, required []string, optional object, readOnly bool) object {
		props := object{}
		for _, key := range required {
			props[key] = object{"type": "string"}
			if key == "track" {
				props[key] = object{"type": "string", "enum": v.tracks()}
			}
		}
		for k, value := range optional {
			props[k] = value
		}
		return object{"name": name, "description": desc, "inputSchema": object{"type": "object", "properties": props, "required": required, "additionalProperties": false}, "annotations": object{"readOnlyHint": readOnly, "destructiveHint": false, "openWorldHint": false}}
	}
	tools := []object{
		build("context", "Load the existing canonical master plan/map excerpts and recent handoff paths for this configured track.", []string{"track"}, nil, true),
		build("search", "Search visible Markdown in the authorized configured vault; returns up to eight relative paths/snippets. Use short task/domain keywords.", []string{"query"}, nil, true),
		build("read", "Read a relative Markdown path with pagination; offsets are Unicode characters in redacted text.", []string{"path"}, object{"offset": object{"type": "integer", "minimum": 0}, "limit": object{"type": "integer", "minimum": 1, "maximum": MaxRead}}, true),
	}
	if v.allowWrite {
		tools = append(tools, build("remember", "Append a separate verified task handoff inside the existing Markdown vault. Do not overwrite canonical notes, save credentials, or duplicate unchanged information.", []string{"track", "task", "title", "summary"}, nil, false))
	}
	return tools
}
func knownTool(name string) bool {
	return name == "context" || name == "search" || name == "read" || name == "remember"
}
func (v *Vault) call(name string, args map[string]json.RawMessage) toolResult {
	allowed := map[string]string{"context": "track", "search": "query", "read": "path offset limit", "remember": "track task title summary"}
	for key := range args {
		if !slices.Contains(strings.Fields(allowed[name]), key) {
			return result(nil, fmt.Errorf("unexpected argument %s", key))
		}
	}
	switch name {
	case "context":
		t, e := v.track(args)
		if e != nil {
			return result(nil, e)
		}
		r, e := v.context(t)
		return result(r, e)
	case "search":
		q, e := textArg(args, "query", 300)
		if e != nil {
			return result(nil, e)
		}
		r, e := v.search(q)
		return result(r, e)
	case "read":
		p, e := textArg(args, "path", 1000)
		if e != nil {
			return result(nil, e)
		}
		offset, e := intArg(args, "offset", 0)
		if e != nil {
			return result(nil, e)
		}
		limit, e := intArg(args, "limit", MaxRead)
		if e != nil {
			return result(nil, e)
		}
		r, e := v.read(p, offset, limit)
		return result(r, e)
	case "remember":
		r, e := v.remember(args)
		return result(r, e)
	}
	return result(nil, errors.New("unknown tool"))
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func response(id json.RawMessage, value any, e *rpcError) object {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	r := object{"jsonrpc": "2.0", "id": id}
	if e == nil {
		r["result"] = value
	} else {
		r["error"] = e
	}
	return r
}
func rpcFail(id json.RawMessage, code int, message string) object {
	return response(id, nil, &rpcError{code, message})
}
func protocolVersion(requested string) string {
	switch requested {
	case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		return requested
	}
	return "2025-11-25"
}
func (v *Vault) handle(line []byte) object {
	if !json.Valid(line) {
		return rpcFail(nil, -32700, "Parse error")
	}
	var req map[string]json.RawMessage
	if json.Unmarshal(line, &req) != nil || req == nil {
		return rpcFail(nil, -32600, "Invalid request")
	}
	id, hasID := req["id"]
	if hasID {
		var value any
		decoder := json.NewDecoder(strings.NewReader(string(id)))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil {
			return rpcFail(nil, -32600, "Invalid request id")
		}
		switch value.(type) {
		case string, json.Number:
		default:
			return rpcFail(nil, -32600, "Invalid request id")
		}
	}
	var protocol, method string
	if json.Unmarshal(req["jsonrpc"], &protocol) != nil || protocol != "2.0" || json.Unmarshal(req["method"], &method) != nil || method == "" {
		return rpcFail(id, -32600, "Invalid request")
	}
	// MCP notifications (including notifications/initialized) never receive a reply.
	if !hasID {
		return nil
	}
	var params map[string]json.RawMessage
	if p := req["params"]; len(p) > 0 && (json.Unmarshal(p, &params) != nil || params == nil) {
		return rpcFail(id, -32602, "Invalid params")
	}
	switch method {
	case "initialize":
		var requested string
		if json.Unmarshal(params["protocolVersion"], &requested) != nil || requested == "" {
			return rpcFail(id, -32602, "Invalid protocolVersion")
		}
		return response(id, object{"protocolVersion": protocolVersion(requested), "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "local-vault", "version": "0.2"}}, nil)
	case "ping":
		return response(id, object{}, nil)
	case "tools/list":
		return response(id, object{"tools": v.tools()}, nil)
	case "tools/call":
		var name string
		if json.Unmarshal(params["name"], &name) != nil || !knownTool(name) || (name == "remember" && !v.allowWrite) {
			return rpcFail(id, -32602, "Unknown or unavailable tool")
		}
		var args map[string]json.RawMessage
		if p := params["arguments"]; len(p) > 0 && (json.Unmarshal(p, &args) != nil || args == nil) {
			return rpcFail(id, -32602, "Invalid arguments")
		}
		return response(id, v.call(name, args), nil)
	default:
		return rpcFail(id, -32601, "Method not found")
	}
}

// Serve exchanges newline-delimited JSON-RPC on stdio; stdout is protocol only.
func (v *Vault) Serve(in io.Reader, out io.Writer) error {
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), 1<<20)
	enc := json.NewEncoder(out)
	for scan.Scan() {
		if reply := v.handle(scan.Bytes()); reply != nil {
			if e := enc.Encode(reply); e != nil {
				return e
			}
		}
	}
	return scan.Err()
}
