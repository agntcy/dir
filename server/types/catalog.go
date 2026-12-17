// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package types

import "fmt"

type CatalogFilters struct {
	RecordFilters
	MediaTypeFilters []MediaTypeFilter
	TagFilters       []TagFilter

	// ArtifactDigests matches records with a module artifact of one of these
	// digests, or an AI Catalog that lists one.
	ArtifactDigests []string

	// TrustContributor is not a filter: it names this Directory as the
	// contributor of the entries' Trust Manifests.
	TrustContributor string

	// PublicURL is not a filter: the Directory's public URL, the publisher of
	// the entry identifiers and the base of the exports that entries link.
	PublicURL string

	// InlineNested is not a filter: an entry embeds the nested catalog of a
	// record with several artifacts instead of linking it.
	InlineNested bool
}

type MediaTypeFilter struct {
	ModuleName        string
	ArtifactMediaType string
}

type TagFilter struct {
	SkillName     string
	DomainName    string
	Annotation    *Annotation
	AnnotationKey string
}

type CatalogQueryOption interface {
	ApplyCatalog(*CatalogFilters)
}

type CatalogFilterOption func(*CatalogFilters)

func (opt FilterOption) ApplyCatalog(cfg *CatalogFilters) {
	if opt != nil {
		opt(&cfg.RecordFilters)
	}
}

func (opt CatalogFilterOption) ApplyCatalog(cfg *CatalogFilters) {
	if opt != nil {
		opt(cfg)
	}
}

func CatalogFiltersFromOptions(opts ...CatalogQueryOption) (*CatalogFilters, error) {
	cfg := &CatalogFilters{}

	for _, opt := range opts {
		if opt == nil {
			return nil, fmt.Errorf("nil catalog query option provided")
		}

		opt.ApplyCatalog(cfg)
	}

	return cfg, nil
}

func WithMediaTypeFilters(filters ...MediaTypeFilter) CatalogFilterOption {
	return func(cfg *CatalogFilters) {
		cfg.MediaTypeFilters = append(cfg.MediaTypeFilters, filters...)
	}
}

// WithTrustContributor names this Directory, as its catalogs' host.identifier
// does, as the contributor of the entries' Trust Manifests.
func WithTrustContributor(contributor string) CatalogFilterOption {
	return func(cfg *CatalogFilters) {
		cfg.TrustContributor = contributor
	}
}

func WithArtifactDigests(digests ...string) CatalogFilterOption {
	return func(cfg *CatalogFilters) {
		cfg.ArtifactDigests = append(cfg.ArtifactDigests, digests...)
	}
}

// WithInlineNested embeds the nested catalog of a record with several
// artifacts, as its export serves it, instead of linking to that export.
func WithInlineNested() CatalogFilterOption {
	return func(cfg *CatalogFilters) {
		cfg.InlineNested = true
	}
}

func WithPublicURL(publicURL string) CatalogFilterOption {
	return func(cfg *CatalogFilters) {
		cfg.PublicURL = publicURL
	}
}

func WithTagFilters(filters ...TagFilter) CatalogFilterOption {
	return func(cfg *CatalogFilters) {
		cfg.TagFilters = append(cfg.TagFilters, filters...)
	}
}
