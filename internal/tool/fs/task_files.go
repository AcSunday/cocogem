package fs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	"github.com/AcSunday/cocogem/internal/tool/doc"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

const MaxTaskFileBytes = 32 << 20

// ReadBinary snapshots a regular file without hard links or symlinks.
func ReadBinary(ctx context.Context, root, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r, local, err := openPath(root, path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	before, err := r.Lstat(local)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errors.New("only regular files are supported")
	}
	f, err := r.OpenFile(local, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || linkCount(info) != 1 {
		return nil, errors.New("only regular files without hard links are supported")
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("file exceeds the %d MiB transfer limit", limit>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("file grew beyond the transfer limit")
	}
	return data, ctx.Err()
}

// TaskFile snapshots bytes independently of the live execution directory.
func TaskFile(ctx context.Context, root, path string) (domconv.Source, domconv.ArtifactFile, error) {
	if filepath.IsAbs(path) {
		var err error
		path, err = filepath.Rel(root, path)
		if err != nil {
			return domconv.Source{}, domconv.ArtifactFile{}, err
		}
	}
	data, err := ReadBinary(ctx, root, path, MaxTaskFileBytes)
	if err != nil {
		return domconv.Source{}, domconv.ArtifactFile{}, err
	}
	name := filepath.Base(path)
	media := doc.FileMediaType(name, data)
	sha := domid.ContentDigest(data)
	source := domconv.Source{Kind: "file_output", Title: name, Path: path, MediaType: media, SHA256: sha, OriginalDigest: sha, OriginalContent: base64.StdEncoding.EncodeToString(data), Content: fmt.Sprintf("Output file %s (%s), %d bytes, SHA-256 %s", name, media, len(data), sha), CapturedAt: domid.Now(), ParseStatus: "available"}
	source.FileSize = len(data)
	if info, err := os.Lstat(filepath.Join(root, path)); err == nil {
		source.FileModifiedAt = info.ModTime().UTC().Format(time.RFC3339Nano)
	}
	return source, domconv.ArtifactFile{Name: name, MediaType: media, Size: len(data), SHA256: sha}, nil
}

// OutputFingerprint keeps even unpublishable old files from blocking a later cleanup task.
func OutputFingerprint(ctx context.Context, root, path string) (string, error) {
	data, err := ReadBinary(ctx, root, path, MaxTaskFileBytes)
	if err == nil {
		return domid.ContentDigest(data), nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	info, statErr := os.Lstat(filepath.Join(root, path))
	if statErr != nil {
		return "", statErr
	}
	return fmt.Sprintf("unavailable:%s:%d:%d", info.Mode(), info.Size(), info.ModTime().UnixNano()), nil
}

// ImageObservation is converted to MCP image content, never sent as base64 prose.
type ImageObservation struct {
	SourceID  string `json:"source_id"`
	MediaType string `json:"image_media_type"`
	Data      string `json:"image_data"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
}

// ImageContent validates, re-encodes PNG pixels and returns a bounded ImageObservation JSON.
func ImageContent(data []byte, sourceID string) (string, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", errors.New("image decoder unavailable for this format; use an installed converter through run_command")
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 20_000_000 {
		return "", errors.New("image exceeds the 20 megapixel decoding limit")
	}
	pixels, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", errors.New("image data could not be decoded")
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, pixels); err != nil {
		return "", err
	}
	if encoded.Len() > 8<<20 {
		return "", errors.New("image exceeds the 8 MiB pixel transfer limit; resize it before viewing")
	}
	out, err := json.Marshal(ImageObservation{SourceID: sourceID, MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(encoded.Bytes()), Width: config.Width, Height: config.Height})
	return string(out), err
}

// ViewImage loads an image from either a bound path or an authorized image
// source (via scope.ResolveAuthorizedImage) and returns decoded pixel JSON.
func ViewImage(ctx context.Context, scope registry.Scope, path, sourceID string) (string, error) {
	if (path == "") == (sourceID == "") {
		return "", errors.New("provide exactly one image path or source_id")
	}
	if scope.ResolveAuthorizedImage != nil {
		source, handled, err := scope.ResolveAuthorizedImage(ctx, sourceID, path)
		if err != nil {
			return "", err
		}
		if handled {
			data, err := base64.StdEncoding.DecodeString(source.OriginalContent)
			if err != nil {
				return "", err
			}
			return ImageContent(data, source.ID)
		}
	}
	if sourceID != "" {
		return "", errors.New("authorized image source resolver is unavailable")
	}
	if scope.ExecutionMode == domperm.ExecutionFullAccess && path != "" {
		candidate := path
		if !filepath.IsAbs(candidate) {
			for _, base := range []string{scope.WorkDir, scope.Root} {
				if base == "" {
					continue
				}
				joined := filepath.Join(base, candidate)
				if _, err := os.Stat(joined); err == nil {
					candidate = joined
					break
				}
			}
		}
		if resolved, err := pathscope.ResolvePhysicalStrict(candidate); err == nil {
			if data, readErr := ReadBinary(ctx, filepath.Dir(resolved), filepath.Base(resolved), 8<<20); readErr == nil {
				if _, imgErr := ImageContent(data, ""); imgErr != nil {
					return "", imgErr
				}
				sha := domid.ContentDigest(data)
				source := domconv.Source{Kind: "image", Title: filepath.Base(resolved), Path: resolved, MediaType: doc.FileMediaType(resolved, data), SHA256: sha, OriginalDigest: sha, OriginalContent: base64.StdEncoding.EncodeToString(data), Content: "Image pixels provided by view_image; visual interpretation is model-assessed.", CapturedAt: domid.Now(), ParseStatus: "available"}
				source, captureErr := scope.Capture(source)
				if captureErr != nil {
					return "", captureErr
				}
				return ImageContent(data, source.ID)
			}
		}
	}
	roots := []string{scope.WorkDir, scope.Root}
	if scope.IOOutputs != "" {
		ioBase := filepath.Dir(scope.IOOutputs)
		local := path
		if filepath.IsAbs(local) {
			local, _ = filepath.Rel(ioBase, local)
		}
		clean := filepath.ToSlash(filepath.Clean(local))
		if clean == "outputs" || len(clean) > len("outputs/") && clean[:len("outputs/")] == "outputs/" {
			roots = append(roots, ioBase)
		} else if scope.ExecutionMode == domperm.ExecutionFullAccess && scope.WorkDir != "" {
			roots = append(roots, ioBase)
		}
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		local := path
		if filepath.IsAbs(path) {
			local, _ = filepath.Rel(root, path)
		}
		data, err := ReadBinary(ctx, root, local, 8<<20)
		if err != nil {
			continue
		}
		if _, err := ImageContent(data, ""); err != nil {
			return "", err
		}
		sha := domid.ContentDigest(data)
		source := domconv.Source{Kind: "image", Title: filepath.Base(local), Path: local, MediaType: doc.FileMediaType(local, data), SHA256: sha, OriginalDigest: sha, OriginalContent: base64.StdEncoding.EncodeToString(data), Content: "Image pixels provided by view_image; visual interpretation is model-assessed.", CapturedAt: domid.Now(), ParseStatus: "available"}
		source, err = scope.Capture(source)
		if err != nil {
			return "", err
		}
		return ImageContent(data, source.ID)
	}
	return "", errors.New("image is unavailable inside this task or its bound project")
}
