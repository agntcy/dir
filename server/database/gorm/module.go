// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gorm

import (
	"time"

	coretypes "github.com/agntcy/dir/api/core/types"
)

type Module struct {
	ID        uint `gorm:"primarykey"`
	CreatedAt time.Time
	UpdatedAt time.Time
	RecordCID string `gorm:"column:record_cid;not null;index"`
	Name      string `gorm:"not null"`
	ModuleID  uint64 `gorm:"column:module_id"`

	// ArtifactMediaType is the OASF module.artifact.media_type value when present
	// (e.g. application/agent-skills+gzip).
	ArtifactMediaType string `gorm:"column:artifact_media_type;index"`

	// ArtifactDigest is the digest of the module's artifact (algorithm:hex),
	// so records can be found by the payload they carry or link.
	ArtifactDigest string `gorm:"column:artifact_digest;index"`

	// Data is the module's structured payload (e.g. the A2A agent card or
	// MCP server definition).
	//
	// TODO: this is a temporary solution. The module data will be stored as a
	// separate artifact in the future and will need to be retrieved differently.
	Data map[string]any `gorm:"column:data;serializer:json"`

	// Artifact is the module's artifact descriptor, linked (urls), embedded
	// (json or data) or both. Every module that has one stores it.
	Artifact *coretypes.ModuleArtifact `gorm:"column:artifact;serializer:json"`
}

func (module *Module) GetName() string {
	return module.Name
}

func (module *Module) GetID() uint64 {
	return module.ModuleID
}

func (module *Module) GetData() map[string]any {
	return module.Data
}

func (module *Module) GetAnnotations() map[string]string {
	// Modules do not store annotations in the database
	return nil
}

func (module *Module) GetArtifactMediaType() string {
	return module.ArtifactMediaType
}

func (module *Module) GetArtifact() *coretypes.ModuleArtifact {
	return module.Artifact
}

// convertModules transforms interface types to Database structs.
func convertModules(modules []coretypes.Module, recordCID string) []Module {
	result := make([]Module, len(modules))
	for i, module := range modules {
		result[i] = Module{
			RecordCID:         recordCID,
			Name:              module.GetName(),
			ModuleID:          module.GetID(),
			Data:              module.GetData(),
			ArtifactMediaType: module.GetArtifactMediaType(),
			ArtifactDigest:    artifactDigest(module.GetArtifact()),
			Artifact:          module.GetArtifact(),
		}
	}

	return result
}

// artifactDigest is the digest of artifact, or "" when the module has none.
func artifactDigest(artifact *coretypes.ModuleArtifact) string {
	if artifact == nil {
		return ""
	}

	return artifact.Digest
}
