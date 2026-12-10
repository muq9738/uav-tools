package terra

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Batch identifies the files in a photo directory at submission time. Digest covers every
// file's relative path, size and SHA-256 content hash, so replacing a photo under the same
// path and file count yields a different batch.
type Batch struct {
	Digest string `json:"digest"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
}

// Windows and macOS shell metadata appears when a folder is browsed and is never imported as a photo.
var shellMetadata = map[string]bool{"thumbs.db": true, "desktop.ini": true, ".ds_store": true}

// Fingerprint hashes all files below dir in lexical path order.
func Fingerprint(ctx context.Context, dir string) (Batch, error) {
	var b Batch
	list := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() || shellMetadata[strings.ToLower(d.Name())] {
			return nil
		}
		info, err := os.Stat(path) // follows file links the way an importer would
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		sum, size, err := hashFile(ctx, path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(list, "%s\x00%d\x00%s\n", filepath.ToSlash(rel), size, sum)
		b.Files++
		b.Bytes += size
		return nil
	})
	if err != nil {
		return Batch{}, err
	}
	if b.Files == 0 {
		return Batch{}, errors.New("照片目录中没有文件")
	}
	b.Digest = hex.EncodeToString(list.Sum(nil))
	return b, nil
}

func hashFile(ctx context.Context, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, readerContext{ctx, f})
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

type readerContext struct {
	ctx context.Context
	r   io.Reader
}

func (r readerContext) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
