// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scan

import (
	"testing"
	"time"
)

func TestConfig_Defaults(t *testing.T) {
	t.Parallel()

	c := &Config{}

	if got := c.GetInterval(); got != DefaultInterval {
		t.Errorf("GetInterval() = %v, want %v", got, DefaultInterval)
	}

	if got := c.GetTTL(); got != DefaultTTL {
		t.Errorf("GetTTL() = %v, want %v", got, DefaultTTL)
	}

	if got := c.GetProcessTimeout(); got != DefaultProcessTimeout {
		t.Errorf("GetProcessTimeout() = %v, want %v", got, DefaultProcessTimeout)
	}

	if got := c.GetMCPCLIPath(); got != DefaultMCPCLIPath {
		t.Errorf("GetMCPCLIPath() = %q, want %q", got, DefaultMCPCLIPath)
	}

	if got := c.GetSkillCLIPath(); got != DefaultSkillCLIPath {
		t.Errorf("GetSkillCLIPath() = %q, want %q", got, DefaultSkillCLIPath)
	}

	if got := c.GetA2ACLIPath(); got != DefaultA2ACLIPath {
		t.Errorf("GetA2ACLIPath() = %q, want %q", got, DefaultA2ACLIPath)
	}
}

func TestConfig_CustomValues(t *testing.T) {
	t.Parallel()

	c := &Config{
		Interval:       2 * time.Hour,
		TTL:            24 * time.Hour,
		ProcessTimeout: 10 * time.Minute,
		MCPCLIPath:     "/opt/mcp-scanner",
		SkillCLIPath:   "/opt/skill-scanner",
		A2ACLIPath:     "/opt/a2a-scanner",
	}

	if got := c.GetInterval(); got != 2*time.Hour {
		t.Errorf("GetInterval() = %v, want 2h", got)
	}

	if got := c.GetTTL(); got != 24*time.Hour {
		t.Errorf("GetTTL() = %v, want 24h", got)
	}

	if got := c.GetProcessTimeout(); got != 10*time.Minute {
		t.Errorf("GetProcessTimeout() = %v, want 10m", got)
	}

	if got := c.GetMCPCLIPath(); got != "/opt/mcp-scanner" {
		t.Errorf("GetMCPCLIPath() = %q", got)
	}

	if got := c.GetSkillCLIPath(); got != "/opt/skill-scanner" {
		t.Errorf("GetSkillCLIPath() = %q", got)
	}

	if got := c.GetA2ACLIPath(); got != "/opt/a2a-scanner" {
		t.Errorf("GetA2ACLIPath() = %q", got)
	}
}
