// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agntcy/dir-importer/config"
	enricherconfig "github.com/agntcy/dir-importer/enricher/config"
	"github.com/agntcy/dir-importer/transformer"
	"github.com/agntcy/dir-importer/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	searchv1 "github.com/agntcy/dir/api/search/v1"
	"github.com/agntcy/dir/client/streaming"
	"google.golang.org/protobuf/types/known/structpb"
)

func defaultSchemaVersion() string {
	return transformer.DefaultSchemaVersion
}

// pendingExtractor stands in until runImport provisions the local model.
type pendingExtractor struct{}

func (pendingExtractor) Extract(context.Context, string) (enricherconfig.ExtractResult, error) {
	return enricherconfig.ExtractResult{}, fmt.Errorf("local model is not set up; run `dirctl init` or pass --mode static")
}

// overrideExtractor uses hand-set skills and/or domains and lets the inner
// extractor fill only the fields that were not set.
type overrideExtractor struct {
	inner   enricherconfig.RecordExtractor
	skills  []enricherconfig.TaxonomyClass
	domains []enricherconfig.TaxonomyClass
}

func (e *overrideExtractor) Extract(ctx context.Context, text string) (enricherconfig.ExtractResult, error) {
	res := enricherconfig.ExtractResult{Skills: e.skills, Domains: e.domains}

	if len(e.skills) > 0 && len(e.domains) > 0 {
		return res, nil
	}

	got, err := e.inner.Extract(ctx, text)
	if err != nil {
		return enricherconfig.ExtractResult{}, fmt.Errorf("extract record: %w", err)
	}

	if len(e.skills) == 0 {
		res.Skills = got.Skills
	}

	if len(e.domains) == 0 {
		res.Domains = got.Domains
	}

	return res, nil
}

type overlayClient struct {
	config.ClientInterface
	overlay recordOverlay
}

func (c *overlayClient) Push(ctx context.Context, record *corev1.Record) (*corev1.RecordRef, error) {
	if err := c.overlay.apply(record); err != nil {
		return nil, err
	}

	ref, err := c.ClientInterface.Push(ctx, record)
	if err != nil {
		return nil, fmt.Errorf("push record: %w", err)
	}

	return ref, nil
}

func (c *overlayClient) PullBatch(ctx context.Context, refs []*corev1.RecordRef) ([]*corev1.Record, error) {
	recs, err := c.ClientInterface.PullBatch(ctx, refs)
	if err != nil {
		return nil, fmt.Errorf("pull records: %w", err)
	}

	return recs, nil
}

func (c *overlayClient) SearchCIDs(ctx context.Context, req *searchv1.SearchCIDsRequest) (streaming.StreamResult[searchv1.SearchCIDsResponse], error) {
	res, err := c.ClientInterface.SearchCIDs(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("search cids: %w", err)
	}

	return res, nil
}

type recordOverlay struct {
	// replaceSkills / replaceDomains, when non-nil (including empty), replace
	// the record field after enrichment. Used for --mode llm, where the enricher
	// cannot skip a field.
	replaceSkills  []enricherconfig.TaxonomyClass
	replaceDomains []enricherconfig.TaxonomyClass
	modules        []map[string]any
}

func (o *options) recordOverlay() recordOverlay {
	over := recordOverlay{modules: o.parsedModules}

	// LLM fills both fields; overwrite the ones the user set by hand.
	if o.Enricher.LLM != nil {
		if len(o.mergedSkills) > 0 {
			over.replaceSkills = entriesToTaxonomy(o.mergedSkills)
		}

		if len(o.mergedDomains) > 0 {
			over.replaceDomains = entriesToTaxonomy(o.mergedDomains)
		}
	}

	return over
}

func (o recordOverlay) needed() bool {
	return o.replaceSkills != nil || o.replaceDomains != nil || len(o.modules) > 0
}

func (o recordOverlay) apply(record *corev1.Record) error {
	if record == nil || record.GetData() == nil || record.GetData().Fields == nil {
		return fmt.Errorf("record has no data")
	}

	data := record.GetData()

	if o.replaceSkills != nil {
		data.Fields["skills"] = nameIDList(o.replaceSkills)
	}

	if o.replaceDomains != nil {
		data.Fields["domains"] = nameIDList(o.replaceDomains)
	}

	if len(o.modules) > 0 {
		if err := appendModules(data, o.modules); err != nil {
			return err
		}
	}

	return nil
}

func nameIDList(entries []enricherconfig.TaxonomyClass) *structpb.Value {
	values := make([]*structpb.Value, 0, len(entries))

	for _, e := range entries {
		st := &structpb.Struct{Fields: map[string]*structpb.Value{}}
		if e.Name != "" {
			st.Fields["name"] = structpb.NewStringValue(e.Name)
		}

		if e.ID != 0 {
			st.Fields["id"] = structpb.NewNumberValue(float64(e.ID))
		}

		values = append(values, structpb.NewStructValue(st))
	}

	return structpb.NewListValue(&structpb.ListValue{Values: values})
}

func appendModules(data *structpb.Struct, modules []map[string]any) error {
	existing := map[string]struct{}{}
	list := &structpb.ListValue{}

	if cur, ok := data.GetFields()["modules"]; ok && cur.GetListValue() != nil {
		list.Values = append(list.Values, cur.GetListValue().GetValues()...)

		for _, v := range list.GetValues() {
			name := v.GetStructValue().GetFields()["name"].GetStringValue()
			if name != "" {
				existing[name] = struct{}{}
			}
		}
	}

	for _, mod := range modules {
		st, err := structpb.NewStruct(mod)
		if err != nil {
			return fmt.Errorf("encode module %q: %w", fmt.Sprint(mod["name"]), err)
		}

		name, _ := mod["name"].(string)
		val := structpb.NewStructValue(st)

		if _, ok := existing[name]; ok {
			return fmt.Errorf("module %q already exists on the record; import only appends modules the importer did not generate", name)
		}

		existing[name] = struct{}{}

		list.Values = append(list.Values, val)
	}

	data.Fields["modules"] = structpb.NewListValue(list)

	return nil
}

// dryRunFiles maps the <cid>.record.json files in dir to their modification
// time. A missing directory is empty: the importer creates it.
func dryRunFiles(dir string) map[string]time.Time {
	files := map[string]time.Time{}

	if dir == "" {
		return files
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return files
	}

	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".record.json") {
			continue
		}

		if info, err := ent.Info(); err == nil {
			files[ent.Name()] = info.ModTime()
		}
	}

	return files
}

// applyOverlayToDryRunDir applies the overlay to the records this run wrote to
// dir: files that were not in `before`, or whose modification time changed. A
// directory that already holds records from an earlier run keeps them untouched.
func applyOverlayToDryRunDir(dir string, over recordOverlay, before map[string]time.Time, result *types.ImportResult) error {
	if !over.needed() || dir == "" {
		return nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			// The dry run failed before it created the directory; its own errors
			// are reported by the summary.
			return nil
		}

		return fmt.Errorf("read dry-run directory %s: %w", dir, err)
	}

	var errs []error

	for _, ent := range entries {
		if !isNewDryRunRecord(ent, before) {
			continue
		}

		if err := overlayOneDryRunFile(dir, ent.Name(), over, result); err != nil {
			errs = append(errs, err)
		}
	}

	result.Errors = append(result.Errors, errs...)

	return errors.Join(errs...)
}

// isNewDryRunRecord reports whether ent is a <cid>.record.json that this run
// wrote: it was not in before, or its modification time changed.
func isNewDryRunRecord(ent os.DirEntry, before map[string]time.Time) bool {
	if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".record.json") {
		return false
	}

	if prev, seen := before[ent.Name()]; seen {
		if info, err := ent.Info(); err == nil && info.ModTime().Equal(prev) {
			return false
		}
	}

	return true
}

// overlayOneDryRunFile applies the overlay to one dry-run record. If the overlay
// fails, the file is removed so the directory holds only records with the
// overlay, and the record is counted as failed like in the live run.
func overlayOneDryRunFile(dir, name string, over recordOverlay, result *types.ImportResult) error {
	path := filepath.Join(dir, name)
	oldCID := strings.TrimSuffix(name, ".record.json")

	newCID, err := overlayDryRunFile(path, over)
	if err != nil {
		if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
			err = errors.Join(err, rmErr)
		}

		result.FailedCount++

		if result.ImportedCount > 0 {
			result.ImportedCount--
		}

		result.ImportedCIDs = removeCID(result.ImportedCIDs, oldCID)

		return err
	}

	if newCID != oldCID {
		replaceCID(result.ImportedCIDs, oldCID, newCID)
	}

	return nil
}

func removeCID(cids []string, cid string) []string {
	out := cids[:0]
	for _, c := range cids {
		if c != cid {
			out = append(out, c)
		}
	}

	return out
}

func replaceCID(cids []string, oldCID, newCID string) {
	for i, c := range cids {
		if c == oldCID {
			cids[i] = newCID
		}
	}
}

func overlayDryRunFile(path string, over recordOverlay) (string, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // Path is inside the import dry-run directory.
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", fmt.Errorf("parse %s: %w", path, err)
	}

	data, err := structpb.NewStruct(obj)
	if err != nil {
		return "", fmt.Errorf("struct %s: %w", path, err)
	}

	rec := &corev1.Record{Data: data}
	if err := over.apply(rec); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}

	payload, err := rec.GetData().MarshalJSON()
	if err != nil {
		return "", fmt.Errorf("encode %s: %w", path, err)
	}

	newCID := rec.GetCid()
	if newCID == "" {
		return "", fmt.Errorf("%s: could not compute the CID of the updated record", path)
	}

	newPath := filepath.Join(filepath.Dir(path), newCID+".record.json")

	if err := os.WriteFile(newPath, payload, 0o640); err != nil { //nolint:gosec,mnd
		return "", fmt.Errorf("write %s: %w", newPath, err)
	}

	if newPath != path {
		if err := os.Remove(path); err != nil {
			return "", fmt.Errorf("replace %s: %w", path, err)
		}
	}

	return newCID, nil
}
