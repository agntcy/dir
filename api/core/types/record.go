// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package types

// Record is an interface that defines methods to access a record's data.
// It abstracts the underlying data structure of a record and allows for different
// implementations and versions to provide unified access to relevant information.
//
//nolint:interfacebloat
type Record interface {
	GetCid() string
	GetAnnotations() map[string]string
	GetSchemaVersion() string
	GetName() string
	GetVersion() string
	GetDescription() string
	GetAuthors() []string
	GetCreatedAt() string
	GetPreviousRecordCid() string
	GetSkills() []Skill
	GetLocators() []Locator
	GetDomains() []Domain
	GetModules() []Module
}

// ModuleArtifact is a module's OASF artifact descriptor, which embeds the
// module's payload (Data or JSON), links it (URLs), or both. MediaType, Digest
// and Size are descriptor.media_type, descriptor.digest and descriptor.size,
// JSON is descriptor.json, Data is the decoded descriptor.data bytes, and URLs
// are descriptor.urls.
type ModuleArtifact struct {
	MediaType string         `json:"media_type,omitempty"`
	Digest    string         `json:"digest,omitempty"`
	Size      uint64         `json:"size,omitempty"`
	URLs      []string       `json:"urls,omitempty"`
	JSON      map[string]any `json:"json,omitzero"` // an embedded {} is kept
	Data      []byte         `json:"data,omitempty"`
}

// Module defines the necessary data for a module.
type Module interface {
	GetAnnotations() map[string]string
	GetName() string
	GetID() uint64
	GetData() map[string]any
	GetArtifactMediaType() string
	GetArtifact() *ModuleArtifact
}

// Skill defines the necessary data for a skill.
//
//nolint:iface
type Skill interface {
	GetAnnotations() map[string]string
	GetName() string
	GetID() uint64
}

// Domain defines the necessary data for a domain.
//
//nolint:iface
type Domain interface {
	GetAnnotations() map[string]string
	GetName() string
	GetID() uint64
}

// Locator defines the necessary data for a locator.
type Locator interface {
	GetAnnotations() map[string]string
	GetType() string
	GetURL() string
}
