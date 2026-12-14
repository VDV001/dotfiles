// Command dvk-statusline serves the Codex terminal footer over newline-delimited JSON-RPC.
package main

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"time"
)

const uri = "ui://daniil-statusline/footer"
const stateKey = "com.openai/codex-statusline-state"

type object map[string]any

var tool = object{
	"name": "statusline", "title": "Панель сессии", "description": "Отображает состояние сессии в нижней строке Codex.",
	"inputSchema": object{"type": "object", "properties": object{}},
	"_meta":       object{"openai/ui": object{"entrypoints": []object{{"type": "statusline", "resourceUri": uri}}}},
}

type server struct {
	git   string
	cache map[string]gitStatus
}

func (s *server) dispatch(method string, params jsontext.Value) (object, int) {
	switch method {
	case "initialize":
		return object{"protocolVersion": "2025-06-18", "capabilities": object{"tools": object{}, "resources": object{}}, "serverInfo": object{"name": "daniil-statusline", "version": "1.0.0"}}, 0
	case "ping":
		return object{}, 0
	case "tools/list":
		return object{"tools": []object{tool}}, 0
	case "resources/list":
		return object{"resources": []object{{"name": "footer", "uri": uri, "mimeType": "application/json"}}}, 0
	case "resources/templates/list":
		return object{"resourceTemplates": []object{}}, 0
	case "tools/call", "resources/read":
		var p struct {
			Name string                    `json:"name"`
			URI  string                    `json:"uri"`
			Meta map[string]jsontext.Value `json:"_meta"`
		}
		if len(params) > 0 && (params.Kind() != '{' || json.Unmarshal(params, &p) != nil) {
			return nil, -32602
		}
		if method == "tools/call" && p.Name == "statusline" {
			return object{"content": []object{{"type": "text", "text": uri}}}, 0
		}
		if method == "resources/read" && p.URI == uri {
			var state session
			if value := p.Meta[stateKey]; len(value) > 0 && json.Unmarshal(value, &state) != nil {
				return nil, -32602
			}
			rendered, err := json.Marshal(s.render(state, time.Now()))
			if err != nil {
				return nil, -32602
			}
			return object{"contents": []object{{"uri": uri, "mimeType": "application/json", "text": string(rendered)}}}, 0
		}
	}
	return nil, -32601
}

func (s *server) reply(line []byte) object {
	var req map[string]jsontext.Value
	var id jsontext.Value
	var result object
	var code int
	switch {
	case !jsontext.Value(line).IsValid():
		code = -32700
	case json.Unmarshal(line, &req) != nil || req == nil:
		code = -32602
	case req["id"] == nil:
		return nil
	default:
		id = req["id"]
		var method string
		if json.Unmarshal(req["method"], &method) != nil {
			code = -32601
		} else {
			result, code = s.dispatch(method, req["params"])
		}
	}
	response := object{"jsonrpc": "2.0", "id": id}
	if code == 0 {
		response["result"] = result
	} else {
		msg := map[int]string{-32700: "Parse error", -32601: "Method not found", -32602: "Invalid parameters"}
		response["error"] = object{"code": code, "message": msg[code]}
	}
	return response
}

func (s *server) serve(r io.Reader, w io.Writer) error {
	reader := bufio.NewReader(r)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			if response := s.reply(line); response != nil {
				data, marshalErr := json.Marshal(response)
				if marshalErr != nil {
					return marshalErr
				}
				if _, writeErr := w.Write(append(data, '\n')); writeErr != nil {
					return writeErr
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: dvk-statusline GIT")
		os.Exit(1)
	}
	s := server{git: os.Args[1], cache: make(map[string]gitStatus)}
	if err := s.serve(os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
}
