// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt

import (
	"fmt"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/oasf-sdk/pkg/translator"
)

func init() {
	RegisterFormatter(FormatMCP, &mcpServerFormatter{})
}

// mcpServerFormatter writes the MCP server definition (server.json) the
// record's integration/mcp artifact stores, as stored.
type mcpServerFormatter struct{}

func (f *mcpServerFormatter) Format(record *corev1.Record) ([]byte, error) {
	payload, ok, err := artifactPayload(record, translator.MCPModuleName)
	if !ok && err == nil {
		err = fmt.Errorf("%w: the record has no %s artifact", ErrUnsupportedRecord, translator.MCPModuleName)
	}

	return payload, err
}

func (f *mcpServerFormatter) FileExtension() string {
	return ExtJSON
}
