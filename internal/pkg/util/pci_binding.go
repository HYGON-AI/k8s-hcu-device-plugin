// SPDX-License-Identifier: Apache-2.0
package util

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PCIDriverGone only treats a missing device/driver as a confirmed loss if
// the PCI inventory itself is visible in the container.
func PCIDriverGone(bdf string) bool { return pciDriverGone("/sys/bus/pci/devices", bdf) }
func pciDriverGone(root, bdf string) bool {
	if bdf == "" || filepath.Base(bdf) != bdf {
		return false
	}
	if _, err := os.Lstat(filepath.Join(root, bdf, "driver")); !os.IsNotExist(err) {
		return false
	}
	_, err := os.Stat(root)
	return err == nil
}

// countPCIBindings counts Hygon display controllers and co-processors. If a
// PCI function disappears during enumeration, do not infer a stable mismatch.
func countPCIBindings(root string) (bound, total int, err error) {
	bindings, err := pciBindings(root)
	if err != nil {
		return 0, 0, err
	}
	for _, ok := range bindings {
		if ok {
			bound++
		}
	}
	return bound, len(bindings), nil
}

func pciBindings(root string) (map[string]bool, error) {
	bindings := make(map[string]bool)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		vendor, err := os.ReadFile(filepath.Join(dir, "vendor"))
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(vendor)) != "0x1d94" {
			continue
		}
		class, err := os.ReadFile(filepath.Join(dir, "class"))
		if err != nil {
			return nil, err
		}
		c := strings.TrimSpace(string(class))
		if !strings.HasPrefix(c, "0x03") && !strings.HasPrefix(c, "0x0b40") {
			continue
		}
		bindings[e.Name()] = false
		if _, err := os.Lstat(filepath.Join(dir, "driver")); err == nil {
			bindings[e.Name()] = true
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read driver for %s: %w", e.Name(), err)
		}
	}
	return bindings, nil
}

// StartColdRebindWatch takes its baseline synchronously, before dcgm.Init can
// block. Only cards actually observed unbound at startup arm this fallback.
func StartColdRebindWatch(onRecovery func(string)) error {
	const root = "/sys/bus/pci/devices"
	bindings, err := pciBindings(root)
	if err != nil {
		return err
	}
	pending := make(map[string]bool)
	for bdf, bound := range bindings {
		if !bound {
			pending[bdf] = false
		}
	}
	if len(pending) > 0 {
		go func() {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if bdf := confirmedColdRebind(root, pending); bdf != "" {
					onRecovery(bdf)
					return
				}
			}
		}()
	}
	return nil
}

// Wait for the HCU driver and its render node twice, not merely a transient
// driver symlink. Errors and half-finished binds reset the confirmation.
func confirmedColdRebind(root string, pending map[string]bool) string {
	for bdf, previous := range pending {
		dir := filepath.Join(root, bdf)
		driver, err := os.Readlink(filepath.Join(dir, "driver"))
		name := filepath.Base(driver)
		renders, _ := filepath.Glob(filepath.Join(dir, "drm", "renderD[0-9]*"))
		ready := err == nil && (name == "hycu" || name == "hydcu") && len(renders) > 0
		if ready && previous {
			return bdf
		}
		pending[bdf] = ready
	}
	return ""
}

// A hot unbind can leave a DMI slot behind; on cold start DMI can
// instead match RSMI. Neither is reason to reinit if sysfs confirms it.
func countsExplainedByUnbind(rsmi, dmi, pci int, inventory func(string) (int, int, error)) bool {
	if rsmi >= pci || (dmi != rsmi && dmi != pci) {
		return false
	}
	bound, total, err := inventory("/sys/bus/pci/devices")
	return err == nil && bound == rsmi && total == pci
}
