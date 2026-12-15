// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package extractor

import (
	"errors"
	"fmt"
)

// ErrNotProvisioned is matched (with errors.Is) by the errors returned when the
// local extractor assets have not been set up and no remote server is configured.
var ErrNotProvisioned = errors.New("OASF extractor assets are not provisioned")

// notProvisionedError keeps its own actionable message while matching
// ErrNotProvisioned.
type notProvisionedError struct{ msg string }

func (e *notProvisionedError) Error() string { return e.msg }

func (e *notProvisionedError) Is(target error) bool { return target == ErrNotProvisioned }

func newNotProvisionedError(format string, args ...any) error {
	return &notProvisionedError{msg: fmt.Sprintf(format, args...)}
}
