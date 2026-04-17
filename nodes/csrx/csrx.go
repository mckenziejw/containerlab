// Copyright 2025 Nokia
// Licensed under the BSD 3-Clause License.
// SPDX-License-Identifier: BSD-3-Clause

package csrx

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	clabconstants "github.com/srl-labs/containerlab/constants"
	clabexec "github.com/srl-labs/containerlab/exec"
	clabnodes "github.com/srl-labs/containerlab/nodes"
	clabtypes "github.com/srl-labs/containerlab/types"
	clabutils "github.com/srl-labs/containerlab/utils"
)

const (
	// licDir is the directory where Junos expects to find the license file.
	licDir  = "/config/license"
	licFile = "license.lic"

	generateable     = true
	generateIfFormat = "eth%d"

	scrapliPlatformName = "juniper_junos"
	NapalmPlatformName  = "junos"

	// startupCfgFile is written to the config directory when a user provides
	// a startup-config. It is loaded via CLI in PostDeploy after the cSRX
	// boot sequence completes.
	startupCfgFile = "startup-config.cfg"

	readyTimeout = 5 * time.Minute
	retryTimer   = 5 * time.Second
	// readyCmd checks that the cSRX boot sequence has completed by looking
	// for the jrestartd service, which is the last thing rc.local starts.
	readyCmd = `pgrep -x jrestartd`
)

var (
	kindNames = []string{"csrx", "juniper_csrx"}
	//go:embed csrx.cfg
	defaultCfgTemplate string

	// csrxPasswordCfg is bind-mounted to /var/local/csrx_password_config_file
	// to prevent the cSRX startup script from overriding the root password
	// with *disabled*.
	//go:embed csrx_password
	csrxPasswordCfg string

	defaultCredentials = clabnodes.NewCredentials("root", "clab123")

	saveCmd = "cli show conf"
)

// Register registers the node in the NodeRegistry.
func Register(r *clabnodes.NodeRegistry) {
	generateNodeAttributes := clabnodes.NewGenerateNodeAttributes(generateable, generateIfFormat)
	platformOpts := &clabnodes.PlatformAttrs{
		ScrapliPlatformName: scrapliPlatformName,
		NapalmPlatformName:  NapalmPlatformName,
	}

	nrea := clabnodes.NewNodeRegistryEntryAttributes(
		defaultCredentials,
		generateNodeAttributes,
		platformOpts,
	)

	r.Register(kindNames, func() clabnodes.Node {
		return new(csrx)
	}, nrea)
}

type csrx struct {
	clabnodes.DefaultNode
}

func (s *csrx) Init(cfg *clabtypes.NodeConfig, opts ...clabnodes.NodeOption) error {
	// Init DefaultNode
	s.DefaultNode = *clabnodes.NewDefaultNode(s)

	s.Cfg = cfg
	for _, o := range opts {
		o(s)
	}

	// mount config and log dirs
	s.Cfg.Binds = append(s.Cfg.Binds,
		fmt.Sprint(filepath.Join(s.Cfg.LabDir, "config"), ":/config"),
		fmt.Sprint(filepath.Join(s.Cfg.LabDir, "log"), ":/var/log"),
		// mount password config file to prevent cSRX startup from setting
		// the root password to *disabled*
		fmt.Sprint(filepath.Join(s.Cfg.LabDir, "config", "csrx_password_config_file"),
			":/var/local/csrx_password_config_file"),
	)

	return nil
}

func (s *csrx) PreDeploy(_ context.Context, params *clabnodes.PreDeployParams) error {
	clabutils.CreateDirectory(s.Cfg.LabDir, clabconstants.PermissionsOpen)
	_, err := s.LoadOrGenerateCertificate(params.Cert, params.TopologyName)
	if err != nil {
		return err
	}
	return createCSRXFiles(s)
}

// Ready waits until the cSRX boot sequence has fully completed.
// It checks for the jrestartd process, which is the last service started
// by the cSRX rc.local script.
func (s *csrx) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()

	log.Debugf("Waiting for cSRX node %q to boot...", s.Cfg.ShortName)

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for cSRX node %s to boot", s.Cfg.ShortName)
		default:
			cmd, _ := clabexec.NewExecCmdFromString(readyCmd)
			execResult, err := s.RunExec(ctx, cmd)
			if err != nil {
				log.Debugf("cSRX %s not ready: %v", s.Cfg.ShortName, err)
				time.Sleep(retryTimer)
				continue
			}

			if execResult.GetReturnCode() == 0 &&
				strings.TrimSpace(execResult.GetStdOutString()) != "" {
				log.Debugf("cSRX node %s boot complete", s.Cfg.ShortName)
				return nil
			}

			time.Sleep(retryTimer)
		}
	}
}

func (s *csrx) PostDeploy(ctx context.Context, _ *clabnodes.PostDeployParams) error {
	log.Debugf("Running postdeploy actions for cSRX %q node", s.Cfg.ShortName)

	// Wait for the cSRX boot sequence to fully complete before running
	// any CLI commands.
	if err := s.Ready(ctx); err != nil {
		return err
	}

	// Build a CLI command that optionally loads the user's startup config
	// and always sets the root password. This is done in a single CLI session
	// so that the startup config and password are committed together,
	// avoiding "missing mandatory statement: root-authentication" errors.
	cliStmts := "configure"
	if s.Config().StartupConfig != "" {
		startupPath := filepath.Join("/config", startupCfgFile)
		cliStmts += fmt.Sprintf("; load override %s", startupPath)
	}
	cliStmts += `; set system root-authentication encrypted-password "$6$lB5c6$Zeud8c6IhCTE6hnZxXBl3ZMZTC2hOx9pxxYUWTHKW1oC32SATWLMH2EXarxWS5k685qMggUfFur1lq.o4p4cg1"`
	cliStmts += "; commit and-quit"

	configCmd := fmt.Sprintf(`cli -c "%s"`, cliStmts)
	cmd, _ := clabexec.NewExecCmdFromString(configCmd)
	execResult, err := s.RunExec(ctx, cmd)
	if err != nil {
		return fmt.Errorf("csrx post-deploy config failed: %w", err)
	}

	if execResult.GetReturnCode() != 0 {
		return fmt.Errorf("csrx post-deploy config failed (rc=%d): %s",
			execResult.GetReturnCode(), execResult.GetStdOutString())
	}

	if s.Config().License != "" {
		d, err := clabutils.SpawnCLIviaExec("juniper_junos", s.Cfg.LongName, s.Runtime.GetName())
		if err != nil {
			return err
		}

		defer d.Close()

		resp, err := d.SendCommand(
			fmt.Sprintf("request system license add %s", filepath.Join(licDir, licFile)),
		)
		if err != nil {
			return err
		} else if resp.Failed != nil {
			return fmt.Errorf(
				"csrx post-deploy license add failed: %w",
				resp.Failed,
			)
		}
		log.Debugf("csrx post-deploy license add completed")
	}

	return nil
}

func (s *csrx) SaveConfig(ctx context.Context) (*clabnodes.SaveConfigResult, error) {
	cmd, _ := clabexec.NewExecCmdFromString(saveCmd)
	execResult, err := s.RunExec(ctx, cmd)
	if err != nil {
		return nil, err
	}

	if execResult.GetStdErrString() != "" {
		return nil, fmt.Errorf("csrx save config failed: %s", execResult.GetStdErrString())
	}

	// path by which to save a config
	confPath := s.Cfg.LabDir + "/config/juniper.conf"
	err = os.WriteFile(confPath, execResult.GetStdOutByteSlice(),
		clabconstants.PermissionsOpen) // skipcq: GO-S2306
	if err != nil {
		return nil, fmt.Errorf(
			"failed to write config by %s path from %s container: %v",
			confPath,
			s.Cfg.ShortName,
			err,
		)
	}
	log.Infof("saved cSRX configuration from %s node to %s\n", s.Cfg.ShortName, confPath)

	return &clabnodes.SaveConfigResult{ConfigPath: confPath}, nil
}

func createCSRXFiles(node clabnodes.Node) error {
	nodeCfg := node.Config()
	// create config and logs directory that will be bind mounted to csrx
	clabutils.CreateDirectory(filepath.Join(nodeCfg.LabDir, "config"),
		clabconstants.PermissionsOpen)
	clabutils.CreateDirectory(filepath.Join(nodeCfg.LabDir, "log"),
		clabconstants.PermissionsOpen)

	// Always write the default config to juniper.conf for mgd -I to load
	// during initialization. The cSRX mgd -I process cannot handle interface
	// references or other complex config; it needs a minimal bootstrap config.
	// We write this directly rather than using GenerateConfig, because
	// GenerateConfig skips writing if the file already exists (e.g. from a
	// previous deploy), and we must always ensure the bootstrap config is
	// what mgd -I sees.
	cfg := filepath.Join(nodeCfg.LabDir, "config", "juniper.conf")
	if err := os.WriteFile(cfg, []byte(defaultCfgTemplate),
		clabconstants.PermissionsOpen); err != nil {
		return fmt.Errorf("node=%s, failed to write bootstrap config: %w", nodeCfg.ShortName, err)
	}

	// If the user provided a startup-config, write it to a separate file.
	// It will be loaded via CLI in PostDeploy after the boot sequence completes.
	if nodeCfg.StartupConfig != "" {
		c, err := os.ReadFile(nodeCfg.StartupConfig)
		if err != nil {
			return err
		}

		dst := filepath.Join(nodeCfg.LabDir, "config", startupCfgFile)
		if err = os.WriteFile(dst, c, clabconstants.PermissionsOpen); err != nil {
			return fmt.Errorf("failed to write startup-config file %v", err)
		}
		log.Debugf("Wrote startup-config to %s", dst)
	}

	// write password config file to prevent cSRX startup from disabling
	// root password authentication
	dst := filepath.Join(nodeCfg.LabDir, "config", "csrx_password_config_file")
	err := clabutils.CreateFile(dst, csrxPasswordCfg)
	if err != nil {
		return fmt.Errorf("failed to write csrx_password_config_file %v", err)
	}
	log.Debug("Writing csrx_password_config_file succeeded")

	if nodeCfg.License != "" {
		// copy license file to node specific lab directory
		src := nodeCfg.License
		dst = filepath.Join(nodeCfg.LabDir, licDir, licFile)

		if err := os.MkdirAll(filepath.Join(nodeCfg.LabDir, licDir),
			clabconstants.PermissionsOpen); err != nil { // skipcq: GSC-G301
			return err
		}

		if err = clabutils.CopyFile(context.Background(), src, dst,
			clabconstants.PermissionsFileDefault); err != nil {
			return fmt.Errorf("file copy [src %s -> dst %s] failed %v", src, dst, err)
		}
		log.Debugf("CopyFile src %s -> dst %s succeeded", src, dst)
	}
	return nil
}
