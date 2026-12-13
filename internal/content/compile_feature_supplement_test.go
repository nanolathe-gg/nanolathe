package content

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nanolathe-gg/nanolathe/vfs"
)

// Host content policy (DESIGN_MODS_MUTATORS §5.6): a supplementary root only
// adds feature names. Its earlier-sorting file must not take a name another
// root defines, and with no supplementary root the first parsed record wins
// as before [02 "Feature record"].
func TestCompileFeaturesSupplementAddsNamesOnly(t *testing.T) {
	write := func(root, name, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pack, base := t.TempDir(), t.TempDir()
	write(pack, "features/a/pack.tdf", "[pad]{footprintx=15;}[extra]{footprintx=3;}")
	write(base, "features/z/base.tdf", "[pad]{footprintx=1;}")
	for _, tc := range []struct {
		supplement bool
		want       int
	}{{false, 15}, {true, 1}} {
		fs := vfs.New()
		if err := fs.MountGameRoots([]vfs.GameRoot{{Dir: pack, Supplement: tc.supplement}, {Dir: base}}); err != nil {
			t.Fatal(err)
		}
		features, err := CompileFeatures(fs)
		fs.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := int(features[CanonicalKey("pad")].FootprintX); got != tc.want {
			t.Errorf("supplement=%v: pad footprint = %d, want %d", tc.supplement, got, tc.want)
		}
		if features[CanonicalKey("extra")] == nil {
			t.Errorf("supplement=%v: the package's own feature is missing", tc.supplement)
		}
	}
}
