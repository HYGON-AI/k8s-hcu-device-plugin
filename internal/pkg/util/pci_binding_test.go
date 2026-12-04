// SPDX-License-Identifier: Apache-2.0
package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnbindRebind(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"0000:00:07.0", "0000:00:08.0"} {
		dir := filepath.Join(root, id)
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"vendor": "0x1d94", "class": "0x0b4000"} {
			if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink("../../../drivers/hycu", filepath.Join(dir, "driver")); err != nil {
			t.Fatal(err)
		}
	}
	id := "0000:00:08.0"
	check := func(want int) {
		t.Helper()
		b, n, err := countPCIBindings(root)
		if err != nil || b != want || n != 2 || pciDriverGone(root, id) != (want == 1) {
			t.Fatalf("got bound=%d total=%d err=%v", b, n, err)
		}
	}
	check(2)
	d := filepath.Join(root, id, "driver")
	if err := os.Remove(d); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := os.Symlink("../../../drivers/hycu", d); err != nil {
		t.Fatal(err)
	}
	check(2)
	if pciDriverGone(filepath.Join(root, "invisible"), id) {
		t.Fatal("missing sysfs is not a confirmed loss")
	}
}

func TestColdRebindWaitsForStableRender(t *testing.T) {
	root := t.TempDir()
	const id = "0000:00:08.0"
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(filepath.Join(dir, "drm"), 0755); err != nil {
		t.Fatal(err)
	}
	pending := map[string]bool{id: false}
	probe := func(want string) {
		t.Helper()
		if got := confirmedColdRebind(root, pending); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	probe("")
	if err := os.Symlink("../../../drivers/hycu", filepath.Join(dir, "driver")); err != nil {
		t.Fatal(err)
	}
	probe("")
	probe("")
	render := filepath.Join(dir, "drm", "renderD129")
	create := func() {
		if err := os.Mkdir(render, 0755); err != nil {
			t.Fatal(err)
		}
	}
	create()
	probe("")
	if err := os.Remove(render); err != nil {
		t.Fatal(err)
	}
	probe("")
	create()
	probe("")
	probe(id)
	if got := confirmedColdRebind(root, nil); got != "" {
		t.Fatalf("unexpected recovery on normal startup: %s", got)
	}
}

func TestMismatchExplainedByUnbind(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		rsmi, dmi, pci, bound, total int
		err                          error
		want                         bool
	}{
		{"hot", 1, 2, 2, 1, 2, nil, true}, {"cold", 1, 1, 2, 1, 2, nil, true},
		{"rebound", 1, 1, 2, 2, 2, nil, false}, {"different inventory", 1, 1, 2, 1, 3, nil, false},
		{"missing DMI device", 1, 0, 2, 1, 2, nil, false}, {"inventory error", 1, 1, 2, 1, 2, os.ErrPermission, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := countsExplainedByUnbind(tc.rsmi, tc.dmi, tc.pci, func(string) (int, int, error) { return tc.bound, tc.total, tc.err })
			if got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}
