// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt

import (
	"fmt"

	corev1 "github.com/agntcy/dir/api/core/v1"
	recordutil "github.com/agntcy/oasf-sdk/pkg/record"
	"github.com/agntcy/oasf-sdk/pkg/translator"
)

// skillBundleMediaType is the media type of a skill artifact that is a gzip
// tar bundle.
const skillBundleMediaType = "application/agent-skills+gzip"

func init() {
	f := &skillFormatter{}
	RegisterFormatter(FormatAgentSkill, f)
	RegisterFormatter(FormatSkill, f)
	RegisterFormatter(FormatAgentSkillBundle, f)
}

// skillFormatter writes the skill a record stores: its SKILL.md, or its gzip
// tar bundle when the skill artifact is one.
type skillFormatter struct{}

func (f *skillFormatter) Format(record *corev1.Record) ([]byte, error) {
	data := record.GetData()
	if data == nil {
		return nil, fmt.Errorf("record contains no data")
	}

	_, module := recordutil.GetModule(data, translator.AgentSkillsModuleName)
	if module.GetFields()["artifact"].GetStructValue().GetFields()["media_type"].GetStringValue() == skillBundleMediaType {
		archive, err := translator.RecordToSkillBundle(data)
		if err != nil {
			return nil, fmt.Errorf("%w: failed to translate record to skill bundle: %w", ErrUnsupportedRecord, err)
		}

		return archive, nil
	}

	skillMarkdown, err := translator.RecordToSkillMarkdown(data)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to translate record to SKILL.md: %w", ErrUnsupportedRecord, err)
	}

	return []byte(skillMarkdown), nil
}

// FileExtension is a SKILL.md's; ExtensionFor names a bundle's.
func (f *skillFormatter) FileExtension() string {
	return ExtMD
}
