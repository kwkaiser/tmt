package taskfiles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
)

const mcpFile = ".mcp.json"

func writeMCP(dir string) error {
	configs, err := RepoFiles(dir, mcpFile)
	if err != nil {
		return err
	}
	out := filepath.Join(dir, mcpFile)
	if len(configs) == 0 {
		if err := os.Remove(out); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	servers := map[string]any{}
	for _, path := range configs {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		cfg, err := decodeObject(data)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		switch s := cfg["mcpServers"].(type) {
		case nil:
		case map[string]any:
			maps.Copy(servers, s)
		default:
			return fmt.Errorf("parse %s: mcpServers is not an object", path)
		}
	}
	data, err := encode(map[string]any{"mcpServers": servers})
	if err != nil {
		return err
	}
	return os.WriteFile(out, data, 0o644)
}

func decodeObject(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
