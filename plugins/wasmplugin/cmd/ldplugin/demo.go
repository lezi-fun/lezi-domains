package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"opendomain/plugins/wasmplugin"
	"strings"
)

// An explicit test-only broker. Running a package locally cannot access the
// application database, user's real domains, environment, files or network.
func offlineTask(p *wasmplugin.Package, scope string, cfg []byte, domain string) (string, error) {
	args := map[string]string{}
	if domain != "" {
		domain = strings.TrimSuffix(strings.ToLower(domain), ".")
		args["domain"] = domain
	}
	input, _ := json.Marshal(args)
	state := map[string]string{}
	runs := []json.RawMessage{}
	for range 2 {
		tx := maps.Clone(state)
		broker := func(ctx context.Context, scope, action, method string, params json.RawMessage) (json.RawMessage, error) {
			var v struct{ Key, Value string }
			if err := json.Unmarshal(params, &v); err != nil {
				return nil, err
			}
			switch method {
			case "storage.get":
				if val, ok := tx[v.Key]; ok {
					return json.Marshal(map[string]any{"found": true, "value": val})
				}
				return json.RawMessage(`{"found":false}`), nil
			case "storage.set":
				tx[v.Key] = v.Value
				return json.RawMessage(`{"stored":true}`), nil
			case "domain.read":
				return json.Marshal(map[string]string{"domain": domain, "kind": "fixture", "status": "offline"})
			}
			return nil, errors.New("operation not available in offline demo")
		}
		result, err := wasmplugin.InvokeWithHost(context.Background(), p, scope, "run", cfg, input, broker)
		if err != nil {
			return "", err
		}
		state = tx
		runs = append(runs, result)
	}
	b, err := json.Marshal(struct {
		Mode string            `json:"mode"`
		Runs []json.RawMessage `json:"runs"`
	}{"offline-demo", runs})
	return string(b), err
}
