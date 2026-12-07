package remux

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func testFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPlan(t *testing.T) {
	root, output := t.TempDir(), t.TempDir()
	mod := filepath.Join(root, "01 Лето.MOD")
	tod := filepath.Join(root, "другой день", "01 Лето.ToD")
	for _, path := range []string{mod, tod, filepath.Join(root, "01 Лето.MOI"), filepath.Join(root, "done.mp4")} {
		testFile(t, path, "")
	}

	for _, tc := range []struct {
		name      string
		input     []string
		outDir    string
		recursive bool
		want      []job
	}{
		{"directory", []string{root}, "", false,
			[]job{{mod, filepath.Join(root, "01 Лето.mp4")}}},
		{"recursive", []string{root}, output, true,
			[]job{{mod, filepath.Join(output, "01 Лето.mp4")}, {tod, filepath.Join(output, "другой день", "01 Лето.mp4")}}},
		{"explicit files without duplicates", []string{mod, tod, mod}, "", false,
			[]job{{mod, filepath.Join(root, "01 Лето.mp4")}, {tod, filepath.Join(root, "другой день", "01 Лето.mp4")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, errs := plan(context.Background(), tc.input, tc.outDir, tc.recursive)
			if len(errs) != 0 || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("plan = %v, %v; want %v", got, errs, tc.want)
			}
		})
	}
}

func TestPlanRejectsCollisionsAndKeepsOtherJobs(t *testing.T) {
	root, output := t.TempDir(), t.TempDir()
	for _, name := range []string{"same.MPG", "same.MOD", "other.mpeg"} {
		testFile(t, filepath.Join(root, name), "")
	}
	got, errs := plan(context.Background(), []string{root}, output, false)
	if len(errs) != 2 || len(got) != 1 || got[0].dest != filepath.Join(output, "other.mp4") {
		t.Fatalf("unexpected jobs or errors: %v, %v", got, errs)
	}
}

func TestPublishDoesNotReplaceExistingOutput(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "temp"), filepath.Join(root, "output.mp4")
	testFile(t, src, "new")
	testFile(t, dst, "keep")
	if err := publish(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("publish should refuse to overwrite, got %v", err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing output changed: %q, %v", data, err)
	}
}
