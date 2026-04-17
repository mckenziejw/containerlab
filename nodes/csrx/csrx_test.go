// Copyright 2025 Nokia
// Licensed under the BSD 3-Clause License.
// SPDX-License-Identifier: BSD-3-Clause

package csrx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	clabnodes "github.com/srl-labs/containerlab/nodes"
	clabtypes "github.com/srl-labs/containerlab/types"
)

func newTestCSRX(cfg *clabtypes.NodeConfig) *csrx {
	n := &csrx{}
	n.DefaultNode = *clabnodes.NewDefaultNode(n)
	n.Cfg = cfg
	return n
}

func TestInitAddsExpectedBinds(t *testing.T) {
	labDir := t.TempDir()
	n := newTestCSRX(&clabtypes.NodeConfig{
		ShortName: "csrx1",
		LabDir:    labDir,
	})

	if err := n.Init(n.Cfg); err != nil {
		t.Fatalf("Init returned error: %v", err)
	}

	wantSuffixes := []string{
		":/config",
		":/var/log",
		":/var/local/csrx_password_config_file",
	}

	for _, suffix := range wantSuffixes {
		found := false
		for _, b := range n.Cfg.Binds {
			if strings.HasSuffix(b, suffix) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected bind with suffix %q, got %v", suffix, n.Cfg.Binds)
		}
	}
}

func TestCreateCSRXFiles(t *testing.T) {
	tests := map[string]struct {
		startupConfig string
		license       string
		wantStartup   bool
		wantLicense   bool
	}{
		"default-config-only": {
			wantStartup: false,
			wantLicense: false,
		},
		"with-startup-config": {
			startupConfig: "hello startup",
			wantStartup:   true,
			wantLicense:   false,
		},
		"with-license": {
			license:     "hello license",
			wantStartup: false,
			wantLicense: true,
		},
		"with-startup-and-license": {
			startupConfig: "hello startup",
			license:       "hello license",
			wantStartup:   true,
			wantLicense:   true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			labDir := t.TempDir()
			cfg := &clabtypes.NodeConfig{
				ShortName: "csrx",
				LabDir:    labDir,
			}

			if tc.startupConfig != "" {
				scPath := filepath.Join(t.TempDir(), "startup.cfg")
				if err := os.WriteFile(scPath, []byte(tc.startupConfig), 0o644); err != nil {
					t.Fatalf("failed to seed startup config: %v", err)
				}
				cfg.StartupConfig = scPath
			}

			if tc.license != "" {
				licPath := filepath.Join(t.TempDir(), "license.lic")
				if err := os.WriteFile(licPath, []byte(tc.license), 0o644); err != nil {
					t.Fatalf("failed to seed license: %v", err)
				}
				cfg.License = licPath
			}

			n := newTestCSRX(cfg)

			if err := createCSRXFiles(n); err != nil {
				t.Fatalf("createCSRXFiles returned error: %v", err)
			}

			// Bootstrap juniper.conf must always exist and must match the embedded template.
			bootstrap := filepath.Join(labDir, "config", "juniper.conf")
			got, err := os.ReadFile(bootstrap)
			if err != nil {
				t.Fatalf("bootstrap juniper.conf not written: %v", err)
			}
			if string(got) != defaultCfgTemplate {
				t.Errorf("bootstrap juniper.conf content mismatch\n got: %q\nwant: %q",
					string(got), defaultCfgTemplate)
			}

			// The password-suppression file must always be written.
			pwFile := filepath.Join(labDir, "config", "csrx_password_config_file")
			if _, err := os.Stat(pwFile); err != nil {
				t.Errorf("csrx_password_config_file not written: %v", err)
			}

			// log directory must be created.
			if _, err := os.Stat(filepath.Join(labDir, "log")); err != nil {
				t.Errorf("log directory not created: %v", err)
			}

			startupDst := filepath.Join(labDir, "config", startupCfgFile)
			if tc.wantStartup {
				data, err := os.ReadFile(startupDst)
				if err != nil {
					t.Errorf("startup-config.cfg not written: %v", err)
				} else if string(data) != tc.startupConfig {
					t.Errorf("startup-config content mismatch: got %q want %q",
						string(data), tc.startupConfig)
				}
			} else {
				if _, err := os.Stat(startupDst); !os.IsNotExist(err) {
					t.Errorf("startup-config.cfg should not exist, got err=%v", err)
				}
			}

			licDst := filepath.Join(labDir, licDir, licFile)
			if tc.wantLicense {
				data, err := os.ReadFile(licDst)
				if err != nil {
					t.Errorf("license file not copied: %v", err)
				} else if string(data) != tc.license {
					t.Errorf("license content mismatch: got %q want %q",
						string(data), tc.license)
				}
			} else {
				if _, err := os.Stat(licDst); !os.IsNotExist(err) {
					t.Errorf("license file should not exist, got err=%v", err)
				}
			}
		})
	}
}

func TestCreateCSRXFilesOverwritesExistingBootstrap(t *testing.T) {
	// A prior failed deploy may have left a stale juniper.conf behind.
	// createCSRXFiles must always overwrite it with the embedded bootstrap
	// template, otherwise mgd -I may see interface/security stanzas it
	// cannot handle during init.
	labDir := t.TempDir()
	cfgDir := filepath.Join(labDir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	stale := filepath.Join(cfgDir, "juniper.conf")
	if err := os.WriteFile(stale, []byte("stale content"), 0o644); err != nil {
		t.Fatalf("seed stale: %v", err)
	}

	n := newTestCSRX(&clabtypes.NodeConfig{
		ShortName: "csrx",
		LabDir:    labDir,
	})

	if err := createCSRXFiles(n); err != nil {
		t.Fatalf("createCSRXFiles returned error: %v", err)
	}

	got, err := os.ReadFile(stale)
	if err != nil {
		t.Fatalf("reading juniper.conf: %v", err)
	}
	if string(got) != defaultCfgTemplate {
		t.Errorf("stale juniper.conf was not overwritten")
	}
}
