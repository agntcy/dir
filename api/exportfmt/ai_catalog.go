// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt

import (
	"fmt"

	corev1 "github.com/agntcy/dir/api/core/v1"
)

// aiCatalogModuleName is catalogv1.AICatalogModuleName, not imported, as
// catalog/v1 imports this package.
const aiCatalogModuleName = "integration/ai_catalog"

func init() {
	RegisterFormatter(FormatAICatalog, &aiCatalogFormatter{})
}

// aiCatalogFormatter writes the AI Catalog document the record's
// integration/ai_catalog artifact stores, as stored, so its digest and its
// publisher's signature still verify.
type aiCatalogFormatter struct{}

func (f *aiCatalogFormatter) Format(record *corev1.Record) ([]byte, error) {
	payload, ok, err := artifactPayload(record, aiCatalogModuleName)
	if !ok && err == nil {
		err = fmt.Errorf("%w: the record has no %s artifact", ErrUnsupportedRecord, aiCatalogModuleName)
	}

	return payload, err
}

func (f *aiCatalogFormatter) FileExtension() string {
	return ExtJSON
}
