// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"testing"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestLocateEndpoints_Targets(t *testing.T) {
	t.Parallel()

	rec := corev1.New(&typesv1.Record{
		SchemaVersion: "1.0.0",
		Name:          "two-mcp",
		Version:       "1.0.0",
		Modules: []*typesv1.Module{
			mcpModule("https://a.example", "https://shared.example"),
			mcpModule("https://shared.example", "https://b.example"),
		},
	})

	got := locateEndpoints(rec)
	want := []locatedEndpoint{
		{url: "https://a.example", target: "/modules/0"},
		{url: "https://shared.example", target: "/modules/0"},
		// Kept for each target that declares it; runEndpointScan scans it once.
		{url: "https://shared.example", target: "/modules/1"},
		{url: "https://b.example", target: "/modules/1"},
	}

	if len(got) != len(want) {
		t.Fatalf("located = %+v, want %+v", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("located[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// mcpModule builds an MCP module with a local stdio connection followed by
// one streamable-http connection per endpoint.
func mcpModule(endpoints ...string) *typesv1.Module {
	conns := []any{
		map[string]any{"type": "stdio", "command": "python server.py"},
	}
	for _, endpoint := range endpoints {
		conns = append(conns, map[string]any{"type": "streamable-http", "url": endpoint})
	}

	data, err := structpb.NewStruct(map[string]any{
		"connections": conns,
	})
	if err != nil {
		panic(err)
	}

	return &typesv1.Module{
		Name: mcpModuleName,
		Data: data,
	}
}
