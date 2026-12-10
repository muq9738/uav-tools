package terra

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFingerprintDetectsReplacedPhotos(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Fingerprint(context.Background(), dir); err == nil {
		t.Fatal("empty directory accepted")
	}
	write("DJI_0001.JPG", "flight-a-1")
	write("sub/DJI_0002.JPG", "flight-a-2")
	original, err := Fingerprint(context.Background(), dir)
	if err != nil || original.Files != 2 || original.Bytes != 20 || len(original.Digest) != 64 {
		t.Fatalf("fingerprint %+v, %v", original, err)
	}
	write("Thumbs.db", "explorer cache")
	write("sub/desktop.ini", "[.ShellClassInfo]")
	if again, _ := Fingerprint(context.Background(), dir); again != original {
		t.Fatalf("shell metadata changed the batch: %+v", again)
	}
	write("sub/DJI_0002.JPG", "flight-b-2") // same path, count and size
	if replaced, _ := Fingerprint(context.Background(), dir); replaced.Digest == original.Digest || replaced.Files != 2 || replaced.Bytes != 20 {
		t.Fatalf("replaced photo not detected: %+v", replaced)
	}
	write("sub/DJI_0002.JPG", "flight-a-2")
	if err := os.Rename(filepath.Join(dir, "sub/DJI_0002.JPG"), filepath.Join(dir, "DJI_0002.JPG")); err != nil {
		t.Fatal(err)
	}
	if moved, _ := Fingerprint(context.Background(), dir); moved.Digest == original.Digest {
		t.Fatal("moved photo not detected")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Fingerprint(ctx, dir); err == nil {
		t.Fatal("cancelled fingerprint succeeded")
	}
}
