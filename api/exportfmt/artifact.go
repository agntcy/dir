// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt

import (
	"encoding/json"
	"fmt"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
)

// artifactPayload returns the payload the artifact of the record's module
// named moduleName embeds: its data byte for byte, so it matches the
// artifact's digest, or its json re-encoded (keys sorted), as descriptor.Payload
// does. Formats that write a module's document as published (a2a, mcp) use it.
// ok is false when the module has no artifact, as in records from before OASF
// 1.2.0, or when the record cannot be decoded, so those fall back to module
// data. A payload that is only linked fails with descriptor.ErrNotEmbedded.
// Every error wraps ErrUnsupportedRecord.
func artifactPayload(record *corev1.Record, moduleName string) ([]byte, bool, error) {
	decoded, err := record.Decode()
	if err != nil {
		return nil, false, nil //nolint:nilerr // a record the decoder rejects has no artifact to read here
	}

	for _, module := range decoded.GetModules() {
		a := module.GetArtifact()
		if module.GetName() != moduleName || a == nil {
			continue
		}

		switch {
		case len(a.Data) > 0:
			return a.Data, true, nil
		case a.JSON != nil:
			payload, err := json.Marshal(a.JSON)
			if err != nil {
				return nil, true, fmt.Errorf("%w: %s artifact json: %w", ErrUnsupportedRecord, moduleName, err)
			}

			return payload, true, nil
		case len(a.URLs) > 0:
			return nil, true, fmt.Errorf("%w: %s artifact: %w", ErrUnsupportedRecord, moduleName, descriptor.ErrNotEmbedded)
		}
	}

	return nil, false, nil
}
