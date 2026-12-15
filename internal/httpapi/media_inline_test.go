package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func testMediaFixtures(t *testing.T) (pngBytes, svgBytes, mp4Bytes, webmBytes []byte) {
	t.Helper()
	var err error
	pngBytes, err = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	svgBytes = []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"><rect width="4" height="4" fill="#000"/></svg>`)
	mp4Bytes = []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p',
		'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00,
		'i', 's', 'o', 'm', 'm', 'p', '4', '1',
		0x00, 0x00, 0x00, 0x08, 'f', 'r', 'e', 'e',
	}
	webmBytes = []byte{
		0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x86, 0x81,
		0x01, 0x42, 0xf7, 0x81, 0x01, 0x42, 0xf2, 0x81,
		0x04, 0x42, 0xf3, 0x81, 0x08, 0x42, 0x82, 0x84,
		'w', 'e', 'b', 'm', 0x00, 0x00, 0x00, 0x01,
	}
	return pngBytes, svgBytes, mp4Bytes, webmBytes
}

func doRawRequest(t *testing.T, client *http.Client, method, rawURL string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func TestArtifactFileInlineMediaCSPAndByteRanges(t *testing.T) {
	pngBytes, svgBytes, mp4Bytes, _ := testMediaFixtures(t)
	htmlBytes := []byte("<!doctype html><script>alert(1)</script>")

	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	api := newDeliveryAPI(t, root, db, nil)

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-art-media", Name: "MediaArtifacts", Root: root, Revision: 1, CreatedAt: now}
	th := domconv.Thread{ID: "th-art-media", WorkspaceID: ws.ID, Title: "Media", Revision: 1, UpdatedAt: now}
	run := domexec.Run{
		ID: "run-art-media", WorkspaceID: ws.ID, ThreadID: th.ID, Status: "succeeded", CreatedAt: now,
		Input: domexec.RunInput{Message: "render media"},
		Delivery: &domconv.Delivery{
			MessageIDs:   []string{},
			ArtifactRefs: []domconv.ArtifactRef{{ID: "art-media", Version: 1}},
		},
	}

	makeFileSource := func(id, name, mediaType string, data []byte) (domconv.Source, domconv.ArtifactFile) {
		sha := digestBytes(data)
		src := domconv.Source{
			ID: id, WorkspaceID: ws.ID, ThreadID: th.ID, RunID: run.ID,
			Kind: "file_output", Title: name, MediaType: mediaType,
			OriginalContent: base64.StdEncoding.EncodeToString(data),
			OriginalDigest:  sha, SHA256: sha, CapturedAt: now,
		}
		file := domconv.ArtifactFile{
			SourceID: id, Name: name, MediaType: mediaType, Size: len(data), SHA256: sha,
		}
		return src, file
	}

	pngSrc, pngFile := makeFileSource("src-art-png", "diagram.png", "image/png", pngBytes)
	svgSrc, svgFile := makeFileSource("src-art-svg", "vector.svg", "image/svg+xml", svgBytes)
	mp4Src, mp4File := makeFileSource("src-art-mp4", "demo.mp4", "video/mp4", mp4Bytes)
	htmlSrc, htmlFile := makeFileSource("src-art-html", "page.html", "text/html", htmlBytes)

	artifact := domconv.Artifact{
		ID: "art-media", Version: 1, Revision: 1, ThreadID: th.ID, RunID: run.ID, StepID: "step-1",
		Type: "report", Title: "Media deliverables", Body: "Attached media", Feedback: "unreviewed", CreatedAt: now,
		Files: []domconv.ArtifactFile{pngFile, svgFile, mp4File, htmlFile},
	}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(run, run.ID, "digest-"+run.ID); err != nil {
			return err
		}
		for _, src := range []domconv.Source{pngSrc, svgSrc, mp4Src, htmlSrc} {
			if err := tx.SaveSource(src); err != nil {
				return err
			}
		}
		return tx.SaveArtifact(artifact)
	}); err != nil {
		t.Fatal(err)
	}

	fileURL := func(sourceID string, inline bool) string {
		u := api.server.URL + "/api/v1/artifacts/art-media/versions/1/files/" + sourceID
		if inline {
			u += "?inline=1"
		}
		return u
	}

	resp, body := doRawRequest(t, api.client, http.MethodGet, fileURL(pngFile.SourceID, true), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Cache-Control") != "private, no-store" ||
		resp.Header.Get("Accept-Ranges") != "bytes" ||
		resp.Header.Get("Last-Modified") != "" ||
		!bytes.Equal(body, pngBytes) {
		t.Fatalf("unexpected PNG inline response: status=%d headers=%v len=%d", resp.StatusCode, resp.Header, len(body))
	}

	resp, _ = doRawRequest(t, api.client, http.MethodGet, fileURL(pngFile.SourceID, false), nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected PNG without inline=1 to be attachment, status=%d disp=%q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, fileURL(svgFile.SourceID, true), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/svg+xml" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		resp.Header.Get("Content-Security-Policy") != "sandbox" ||
		!bytes.Equal(body, svgBytes) {
		t.Fatalf("unexpected SVG inline response: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	resp, _ = doRawRequest(t, api.client, http.MethodGet, fileURL(svgFile.SourceID, false), nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") ||
		resp.Header.Get("Content-Security-Policy") == "sandbox" {
		t.Fatalf("unexpected SVG attachment response: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, fileURL(mp4File.SourceID, true), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp4" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		resp.Header.Get("Accept-Ranges") != "bytes" ||
		!bytes.Equal(body, mp4Bytes) {
		t.Fatalf("unexpected MP4 inline response: status=%d headers=%v len=%d", resp.StatusCode, resp.Header, len(body))
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, fileURL(mp4File.SourceID, true), map[string]string{"Range": "bytes=0-3"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/mp4" ||
		resp.Header.Get("Content-Range") != "bytes 0-3/32" ||
		resp.Header.Get("Accept-Ranges") != "bytes" ||
		!bytes.Equal(body, mp4Bytes[0:4]) {
		t.Fatalf("unexpected MP4 range response: status=%d headers=%v body=%x", resp.StatusCode, resp.Header, body)
	}

	resp, body = doRawRequest(t, api.client, http.MethodHead, fileURL(mp4File.SourceID, true), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp4" ||
		resp.Header.Get("Accept-Ranges") != "bytes" || len(body) != 0 {
		t.Fatalf("unexpected MP4 HEAD response: status=%d headers=%v bodyLen=%d", resp.StatusCode, resp.Header, len(body))
	}

	resp, _ = doRawRequest(t, api.client, http.MethodGet, fileURL(mp4File.SourceID, false), nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected MP4 without inline=1 to be attachment, status=%d disp=%q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}

	resp, _ = doRawRequest(t, api.client, http.MethodGet, fileURL(htmlFile.SourceID, true), nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("HTML artifact must stay attachment with inline=1, status=%d disp=%q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}

	if status := api.unauthenticated("/api/v1/artifacts/art-media/versions/1/files/" + mp4File.SourceID + "?inline=1"); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated artifact video request = %d, want 401", status)
	}
}

func TestSourceOriginalInlineVideoAndUploadClassification(t *testing.T) {
	_, svgBytes, mp4Bytes, webmBytes := testMediaFixtures(t)

	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	api := newDeliveryAPI(t, root, db, nil)

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-src-media", Name: "MediaSources", Root: root, Revision: 1, CreatedAt: now}
	th := domconv.Thread{ID: "th-src-media", WorkspaceID: ws.ID, Title: "Sources", Revision: 1, UpdatedAt: now}
	webmSrc := domconv.Source{
		ID: "src-webm-1", WorkspaceID: ws.ID, ThreadID: th.ID, RunID: "run-src-1",
		Kind: "video", Title: "walkthrough.webm", Path: "captures/walkthrough.webm",
		MediaType: "video/webm; codecs=vp9", OriginalContent: base64.StdEncoding.EncodeToString(webmBytes),
		CapturedAt: now,
	}
	svgSrc := domconv.Source{
		ID: "src-svg-1", WorkspaceID: ws.ID, ThreadID: th.ID, RunID: "run-src-1",
		Kind: "image", Title: "untrusted.svg", Path: "captures/untrusted.svg",
		MediaType: "image/svg+xml", OriginalContent: base64.StdEncoding.EncodeToString(svgBytes),
		CapturedAt: now,
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(domexec.Run{
			ID: "run-src-1", WorkspaceID: ws.ID, ThreadID: th.ID, Status: "succeeded", CreatedAt: now,
		}, "run-src-1-key", "run-src-1-digest"); err != nil {
			return err
		}
		if err := tx.SaveSource(webmSrc); err != nil {
			return err
		}
		return tx.SaveSource(svgSrc)
	}); err != nil {
		t.Fatal(err)
	}

	var bodyBuf bytes.Buffer
	writer := multipart.NewWriter(&bodyBuf)
	part, err := writer.CreateFormFile("file", "clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(mp4Bytes); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	uploadReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, api.server.URL+"/api/v1/threads/"+th.ID+"/sources", &bodyBuf)
	if err != nil {
		t.Fatal(err)
	}
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	uploadReq.Header.Set("X-CSRF-Token", api.csrf)
	uploadResp, err := api.client.Do(uploadReq)
	if err != nil {
		t.Fatal(err)
	}
	uploadRaw, _ := io.ReadAll(uploadResp.Body)
	_ = uploadResp.Body.Close()
	if uploadResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload MP4 status = %d: %s", uploadResp.StatusCode, uploadRaw)
	}
	var imported domconv.SourceImport
	if err := json.Unmarshal(uploadRaw, &imported); err != nil {
		t.Fatal(err)
	}
	if imported.Kind != "video" || imported.MediaType != "video/mp4" || imported.ParseStatus != "available" {
		t.Fatalf("unexpected imported video source: %+v", imported)
	}

	mp4URL := api.server.URL + "/api/v1/sources/" + imported.ID + "/original"
	resp, body := doRawRequest(t, api.client, http.MethodGet, mp4URL+"?inline=1", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp4" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		resp.Header.Get("Accept-Ranges") != "bytes" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Cache-Control") != "private, no-store" ||
		!bytes.Equal(body, mp4Bytes) {
		t.Fatalf("unexpected source MP4 inline response: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, mp4URL+"?inline=1", map[string]string{"Range": "bytes=4-11"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/mp4" ||
		resp.Header.Get("Content-Range") != "bytes 4-11/32" || !bytes.Equal(body, mp4Bytes[4:12]) {
		t.Fatalf("unexpected source MP4 range response: status=%d headers=%v body=%x", resp.StatusCode, resp.Header, body)
	}

	resp, _ = doRawRequest(t, api.client, http.MethodGet, mp4URL, nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected source MP4 without inline=1 to be attachment, status=%d disp=%q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}

	webmURL := api.server.URL + "/api/v1/sources/src-webm-1/original?inline=1"
	resp, body = doRawRequest(t, api.client, http.MethodGet, webmURL, map[string]string{"Range": "bytes=0-3"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/webm" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		resp.Header.Get("Content-Range") != "bytes 0-3/32" || !bytes.Equal(body, webmBytes[0:4]) {
		t.Fatalf("unexpected source WebM range response: status=%d headers=%v body=%x", resp.StatusCode, resp.Header, body)
	}

	resp, _ = doRawRequest(t, api.client, http.MethodGet, api.server.URL+"/api/v1/sources/src-svg-1/original?inline=1", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected non-allowlisted SVG source to downgrade to attachment octet-stream, status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	if status := api.unauthenticated("/api/v1/sources/" + imported.ID + "/original?inline=1"); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated source video request = %d, want 401", status)
	}
}

func TestThreadFileAndRawStreamVideoRangeSourceFallbackAndGuards(t *testing.T) {
	pngBytes, svgBytes, mp4Bytes, webmBytes := testMediaFixtures(t)

	baseRoot := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(baseRoot); err == nil {
		baseRoot = resolved
	}
	wsRoot := filepath.Join(baseRoot, "repo")
	if err := os.MkdirAll(wsRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsRoot, "demo.mp4"), mp4Bytes, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsRoot, "chart.svg"), svgBytes, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsRoot, "blob.bin"), []byte{0x00, 0xff, 0x10, 0x20, 0x30}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsRoot, ".env"), []byte("API_SECRET=hunter2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	writeSparse := func(name string, prefix []byte, size int64) {
		t.Helper()
		f, err := os.Create(filepath.Join(wsRoot, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write(prefix); err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
	}
	writeSparse("oversize.png", pngBytes, maxThreadImageBytes+1)
	writeSparse("large.mp4", mp4Bytes, maxThreadImageBytes+1024)
	writeSparse("oversize.mp4", mp4Bytes, maxThreadVideoBytes+1)

	db, err := store.Open(filepath.Join(baseRoot, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	engine := &appengine.Engine{Store: db, AllowedRoots: []string{baseRoot}, AllowedModels: []string{"default"}}
	api := newDeliveryAPI(t, baseRoot, db, engine)

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-th-media", Name: "ThreadMedia", Root: wsRoot, Revision: 1, CreatedAt: now}
	member := domws.Agent{ID: "coder", WorkspaceID: ws.ID, DisplayName: "Coder", Handle: "coder", Model: "default", Revision: 1}
	th := domconv.Thread{ID: "th-media", WorkspaceID: ws.ID, Title: "Media thread", CoordinatorID: member.ID, AgentIDs: []string{member.ID}, Revision: 1, UpdatedAt: now}

	capturedShot := domconv.Source{
		ID: "src-shot-1", WorkspaceID: ws.ID, ThreadID: th.ID, RunID: "run-m-1",
		Kind: "image", Title: "page_preview.png", Path: "captures/page_preview.png",
		MediaType: "image/png", OriginalContent: base64.StdEncoding.EncodeToString(pngBytes),
		CapturedAt: now,
	}
	capturedVideo := domconv.Source{
		ID: "src-vid-1", WorkspaceID: ws.ID, ThreadID: th.ID, RunID: "run-m-1",
		Kind: "video", Title: "demo_capture.webm", Path: "captures/demo_capture.webm",
		MediaType: "video/webm", OriginalContent: base64.StdEncoding.EncodeToString(webmBytes),
		CapturedAt: now,
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(domexec.Run{
			ID: "run-m-1", WorkspaceID: ws.ID, ThreadID: th.ID, Status: "succeeded", CreatedAt: now,
		}, "run-m-1-key", "run-m-1-digest"); err != nil {
			return err
		}
		if err := tx.SaveSource(capturedShot); err != nil {
			return err
		}
		return tx.SaveSource(capturedVideo)
	}); err != nil {
		t.Fatal(err)
	}

	var videoView ThreadFileView
	rawVideoView := api.call("GET", "/api/v1/threads/th-media/file?path=demo.mp4", nil, nil, http.StatusOK, &videoView)
	validateResponse(t, "/api/v1/threads/{id}/file", "get", http.StatusOK, rawVideoView)
	if videoView.Kind != "video" || videoView.MediaType != "video/mp4" ||
		videoView.RawURL != "/api/v1/threads/th-media/file/raw?path=demo.mp4" {
		t.Fatalf("unexpected disk video ThreadFileView: %+v", videoView)
	}

	resp, body := doRawRequest(t, api.client, http.MethodGet, api.server.URL+videoView.RawURL, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp4" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		resp.Header.Get("Accept-Ranges") != "bytes" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Cache-Control") != "private, no-store" ||
		!bytes.Equal(body, mp4Bytes) {
		t.Fatalf("unexpected raw disk video response: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, api.server.URL+videoView.RawURL, map[string]string{"Range": "bytes=0-3"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/mp4" ||
		resp.Header.Get("Content-Range") != "bytes 0-3/32" || !bytes.Equal(body, mp4Bytes[0:4]) {
		t.Fatalf("unexpected raw disk video range response: status=%d headers=%v body=%x", resp.StatusCode, resp.Header, body)
	}

	resp, body = doRawRequest(t, api.client, http.MethodHead, api.server.URL+videoView.RawURL, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "video/mp4" ||
		resp.Header.Get("Accept-Ranges") != "bytes" || len(body) != 0 {
		t.Fatalf("unexpected raw disk video HEAD response: status=%d headers=%v bodyLen=%d", resp.StatusCode, resp.Header, len(body))
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, api.server.URL+"/api/v1/threads/th-media/file/raw?path=chart.svg", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/svg+xml" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") ||
		resp.Header.Get("Content-Security-Policy") != "sandbox" || !bytes.Equal(body, svgBytes) {
		t.Fatalf("unexpected raw SVG response: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	var srcVideoView ThreadFileView
	rawSrcVideo := api.call("GET", "/api/v1/threads/th-media/file?path="+url.QueryEscape("captures/demo_capture.webm"), nil, nil, http.StatusOK, &srcVideoView)
	validateResponse(t, "/api/v1/threads/{id}/file", "get", http.StatusOK, rawSrcVideo)
	if srcVideoView.Kind != "video" || srcVideoView.RootKind != "source" ||
		srcVideoView.RawURL != "/api/v1/sources/src-vid-1/original?inline=1" {
		t.Fatalf("unexpected captured video ThreadFileView: %+v", srcVideoView)
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, api.server.URL+"/api/v1/threads/th-media/file/raw?path="+url.QueryEscape("captures/page_preview.png"), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") || !bytes.Equal(body, pngBytes) {
		t.Fatalf("unexpected captured image file/raw fallback: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, api.server.URL+"/api/v1/threads/th-media/file/raw?path="+url.QueryEscape("captures/demo_capture.webm"), map[string]string{"Range": "bytes=0-3"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/webm" ||
		resp.Header.Get("Content-Range") != "bytes 0-3/32" || !bytes.Equal(body, webmBytes[0:4]) {
		t.Fatalf("unexpected captured video file/raw range fallback: status=%d headers=%v body=%x", resp.StatusCode, resp.Header, body)
	}

	resp, body = doRawRequest(t, api.client, http.MethodGet, api.server.URL+"/api/v1/threads/th-media/file/raw?path=large.mp4", map[string]string{"Range": "bytes=0-3"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/mp4" || !bytes.Equal(body, mp4Bytes[0:4]) {
		t.Fatalf("expected >16MiB video to stream range, status=%d headers=%v body=%x", resp.StatusCode, resp.Header, body)
	}
	if _, status := api.callStatus("GET", "/api/v1/threads/th-media/file/raw?path=oversize.png", nil, nil); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >16MiB image on file/raw, got %d", status)
	}
	if _, status := api.callStatus("GET", "/api/v1/threads/th-media/file/raw?path=oversize.mp4", nil, nil); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >64MiB video on file/raw, got %d", status)
	}
	if _, status := api.callStatus("GET", "/api/v1/threads/th-media/file/raw?path=.env", nil, nil); status != http.StatusForbidden {
		t.Fatalf("expected 403 for .env on file/raw, got %d", status)
	}
	if _, status := api.callStatus("GET", "/api/v1/threads/th-media/file/raw?path=blob.bin", nil, nil); status != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for unsupported binary on file/raw, got %d", status)
	}
	if _, status := api.callStatus("GET", "/api/v1/threads/th-media/file/raw?path=missing.mp4", nil, nil); status != http.StatusNotFound {
		t.Fatalf("expected 404 for missing file on file/raw, got %d", status)
	}
	if status := api.unauthenticated("/api/v1/threads/th-media/file/raw?path=demo.mp4"); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated file/raw = %d, want 401", status)
	}
}
