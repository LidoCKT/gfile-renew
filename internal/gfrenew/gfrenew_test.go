package gfrenew

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseLifetimesFromJS(t *testing.T) {
	sample := `
	var gf_lifetime = {
		lists : [
			// 3,
			5,
			/* 99, 12 */
			7,
			14,
			// 21,
			30,
			60,
			100,
			150,
		],
	};`
	got := ParseLifetimesFromJS(sample)
	want := []int{5, 7, 14, 30, 60, 100, 150}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := ParseLifetimesFromJS("var x = 1;"); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

func TestNormalizeProxyURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"127.0.0.1:1080", "socks5h://127.0.0.1:1080", false},
		{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080", false},
		{"socks4a://127.0.0.1:1080", "socks4a://127.0.0.1:1080", false},
		{"http://proxy.local:8080", "http://proxy.local:8080", false},
		{"https://user:pass@proxy.local:8443", "https://user:pass@proxy.local:8443", false},
		{"ftp://127.0.0.1:21", "", true},
		{"socks5://", "", true},
	}
	for _, tc := range cases {
		got, err := NormalizeProxyURL(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeProxyURL(%q) expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeProxyURL(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeProxyURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseContentDispositionFilename(t *testing.T) {
	if got := ParseContentDispositionFilename(`attachment; filename*=UTF-8''%E6%B5%8B%E8%AF%95.txt`); got != "测试.txt" {
		t.Fatalf("got %q", got)
	}
	if got := ParseContentDispositionFilename(`attachment; filename="movie.mp4"`); got != "movie.mp4" {
		t.Fatalf("got %q", got)
	}
	if got := ParseContentDispositionFilename(`attachment; filename=plain.zip; size=10`); got != "plain.zip" {
		t.Fatalf("got %q", got)
	}
}

func TestBuildDownloadURL(t *testing.T) {
	got, err := BuildDownloadURL("https://39.gigafile.nu/0301-test", "0301-test", "a&b=c")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "https://39.gigafile.nu/download.php?dlkey=a%26b%3Dc&file=0301-test"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestParseDownloadPageSingleAndMatomete(t *testing.T) {
	var apiHit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/0301-single":
			_, _ = w.Write([]byte(`<html><body><span id="dl">video.mp4</span><span class="dl_size">5 MB</span></body></html>`))
		case "/0301-mato":
			_, _ = w.Write([]byte(`<html><body><div id="contents_matomete">
				<div class="matomete_file">
					<div class="matomete_file_info"><span>1</span><span>part1.rar</span><span>（10 MB）</span></div>
					<button class="download_panel_btn_dl" onclick="download(0, '0301-f1')"></button>
				</div>
				<div class="matomete_file">
					<div class="matomete_file_info"><span>2</span><span>part2.rar</span><span>（20 MB）</span></div>
					<button class="download_panel_btn_dl" onclick="download(1, '0301-f2')"></button>
				</div>
			</div></body></html>`))
		default:
			apiHit.Store(true)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Rewrite roundtripper to redirect gigafile hosts to httptest server while keeping Request.URL intact.
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.URL.Scheme = "http"
			clone.URL.Host = strings.TrimPrefix(srv.URL, "http://")
			resp, err := http.DefaultTransport.RoundTrip(clone)
			if resp != nil {
				resp.Request = req
			}
			return resp, err
		}),
	}

	files, finalURL, err := ParseDownloadPage(context.Background(), client, "https://38.gigafile.nu/0301-single", nil)
	if err != nil {
		t.Fatalf("single parse failed: %v", err)
	}
	if finalURL != "https://38.gigafile.nu/0301-single" {
		t.Fatalf("unexpected finalURL: %s", finalURL)
	}
	if len(files) != 1 || files[0].Name != "video.mp4" || files[0].SizeStr != "5 MB" || files[0].FileID != "0301-single" {
		t.Fatalf("unexpected single files: %+v", files)
	}

	mFiles, _, err := ParseDownloadPage(context.Background(), client, "https://38.gigafile.jp/0301-mato", nil)
	if err != nil {
		t.Fatalf("matomete parse failed: %v", err)
	}
	if len(mFiles) != 2 || mFiles[0].FileID != "0301-f1" || mFiles[1].FileID != "0301-f2" {
		t.Fatalf("unexpected matomete files: %+v", mFiles)
	}
	if apiHit.Load() {
		t.Fatalf("unexpected fallback hit")
	}
}

func TestUploaderSendsRealNameAndBlobAndAbortsOnFailure(t *testing.T) {
	dir := t.TempDir()
	// 0-byte rejection
	emptyPath := filepath.Join(dir, "empty.bin")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	u0 := &Uploader{FilePath: emptyPath, Client: &http.Client{}, Lifetime: 150, Server: "50.gigafile.nu"}
	if _, err := u0.Upload(context.Background()); err == nil {
		t.Fatal("expected error for 0-byte file")
	}

	// Real UTF-8 upload name and "blob" filename
	filePath := filepath.Join(dir, "local_safe_.bin")
	payload := []byte("hello-gigafile-renew")
	if err := os.WriteFile(filePath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	var gotName, gotLifetime, gotFilePartName string
	var gotBytes []byte
	okClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			_, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
			if err != nil {
				t.Errorf("parse content-type: %v", err)
			}
			mr := multipart.NewReader(req.Body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Errorf("read part: %v", err)
					break
				}
				data, _ := io.ReadAll(p)
				switch p.FormName() {
				case "name":
					gotName = string(data)
				case "lifetime":
					gotLifetime = string(data)
				case "file":
					gotFilePartName = p.FileName()
					gotBytes = data
				}
			}
			body, _ := json.Marshal(UploadResult{URL: "https://50.gigafile.nu/new1", DelKey: "1234", Status: 0})
			return &http.Response{
				StatusCode: 200,
				Body:       io.NopCloser(bytes.NewReader(body)),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		}),
	}
	u := &Uploader{
		FilePath:   filePath,
		UploadName: "真实:文件?.bin",
		Client:     okClient,
		Lifetime:   150,
		Server:     "50.gigafile.nu",
	}
	res, err := u.Upload(context.Background())
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	if res.URL != "https://50.gigafile.nu/new1" || gotName != "真实:文件?.bin" || gotLifetime != "150" || gotFilePartName != "blob" || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("unexpected upload fields: name=%q lifetime=%q filePart=%q bytes=%q res=%+v",
			gotName, gotLifetime, gotFilePartName, string(gotBytes), res)
	}

	// Multi-chunk failure aborts cleanly without deadlock
	bigPath := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(bigPath, bytes.Repeat([]byte("a"), 64*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	failClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			_, params, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
			mr := multipart.NewReader(req.Body, params["boundary"])
			chunk := ""
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					return nil, err
				}
				b, _ := io.ReadAll(p)
				if p.FormName() == "chunk" {
					chunk = string(b)
				}
			}
			status := 0
			if chunk == "1" {
				status = 1
			}
			body, _ := json.Marshal(UploadResult{Status: status})
			return &http.Response{
				StatusCode: 200,
				Body:       io.NopCloser(bytes.NewReader(body)),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		}),
	}
	start := time.Now()
	uf := &Uploader{
		FilePath:   bigPath,
		UploadName: "big.bin",
		Client:     failClient,
		Lifetime:   150,
		Server:     "50.gigafile.nu",
		ChunkSize:  16 * 1024,
		Workers:    3,
	}
	if _, err := uf.Upload(context.Background()); err == nil {
		t.Fatal("expected multi-chunk upload failure")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("failure abort took too long: %v", elapsed)
	}
}

func TestRenewPreservesDuplicateOriginalNamesInSubdirs(t *testing.T) {
	tempBase := t.TempDir()
	var uploadedNames []string
	var uploadedURLs []string

	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case req.URL.Path == "/download.php":
				h := make(http.Header)
				h.Set("Content-Disposition", `attachment; filename="same.txt"`)
				h.Set("Content-Length", "5")
				return &http.Response{
					StatusCode: 200,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader("hello")),
					Request:    req,
				}, nil
			case req.URL.Path == "/upload_chunk.php":
				_, params, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
				mr := multipart.NewReader(req.Body, params["boundary"])
				for {
					p, err := mr.NextPart()
					if err == io.EOF {
						break
					}
					data, _ := io.ReadAll(p)
					if p.FormName() == "name" {
						uploadedNames = append(uploadedNames, string(data))
					}
				}
				newURL := "https://50.gigafile.nu/new-" + strings.TrimSpace(string(rune('0'+len(uploadedNames))))
				uploadedURLs = append(uploadedURLs, newURL)
				body, _ := json.Marshal(UploadResult{URL: newURL, DelKey: "1234", Status: 0})
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader(body)),
					Request:    req,
				}, nil
			case strings.HasPrefix(req.URL.Path, "/new-"):
				html := `<span id="dl">same.txt</span><span class="dl_size">5 B</span>`
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(html)),
					Request:    req,
				}, nil
			default:
				return &http.Response{
					StatusCode: 404,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("not found")),
					Request:    req,
				}, nil
			}
		}),
	}

	results, tempDir, err := Renew(context.Background(), Options{
		Client: client,
		Files: []FileInfo{
			{Name: "s***.txt", SizeStr: "5 B", FileID: "f1"},
			{Name: "s***.txt", SizeStr: "5 B", FileID: "f2"},
		},
		PageURL:   "https://39.gigafile.nu/mato",
		Lifetime:  150,
		MultiMode: "separate",
		Server:    "50.gigafile.nu",
		Verify:    true,
		TempBase:  tempBase,
	})
	if err != nil {
		t.Fatalf("renew failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if !reflect.DeepEqual(uploadedNames, []string{"same.txt", "same.txt"}) {
		t.Fatalf("expected exact original names without prefix, got %v", uploadedNames)
	}
	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("expected tempDir to be cleaned up, stat err=%v", err)
	}
}

func TestSettingsAndHistoryPersistence(t *testing.T) {
	dir := t.TempDir()

	// Defaults when missing
	s := LoadSettingsFromDir(dir)
	if !s.RememberProxy || !s.AutoClipboard || !s.Verify || s.Theme != "system" || s.DefaultMultiMode != "matomete" {
		t.Fatalf("unexpected defaults: %+v", s)
	}

	// Saving with remember_proxy=true retains proxy
	s.Proxy = "socks5h://127.0.0.1:1080"
	s.Theme = "dark"
	s.TempDir = filepath.Join(dir, "tmp")
	if err := SaveSettingsToDir(dir, s); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	loaded := LoadSettingsFromDir(dir)
	if loaded.Proxy != "socks5h://127.0.0.1:1080" || loaded.Theme != "dark" || loaded.TempDir != s.TempDir {
		t.Fatalf("unexpected loaded settings: %+v", loaded)
	}

	// Saving with remember_proxy=false clears stored proxy
	loaded.RememberProxy = false
	if err := SaveSettingsToDir(dir, loaded); err != nil {
		t.Fatalf("save settings without proxy: %v", err)
	}
	if after := LoadSettingsFromDir(dir); after.Proxy != "" {
		t.Fatalf("expected empty proxy when remember_proxy=false, got %q", after.Proxy)
	}

	// History prepend and clear
	if err := AppendHistoryInDir(dir, HistoryEntry{ID: "1", OriginalURL: "https://1.gigafile.nu/a", Lifetime: 150}); err != nil {
		t.Fatalf("append history 1: %v", err)
	}
	if err := AppendHistoryInDir(dir, HistoryEntry{ID: "2", OriginalURL: "https://2.gigafile.nu/b", Lifetime: 100}); err != nil {
		t.Fatalf("append history 2: %v", err)
	}
	h := LoadHistoryFromDir(dir)
	if len(h) != 2 || h[0].ID != "2" || h[1].ID != "1" {
		t.Fatalf("unexpected history order: %+v", h)
	}
	if err := ClearHistoryInDir(dir); err != nil {
		t.Fatalf("clear history: %v", err)
	}
	if h := LoadHistoryFromDir(dir); len(h) != 0 {
		t.Fatalf("expected empty history after clear, got %+v", h)
	}
}

func TestUploaderStrictChunkOrderWithContentLength(t *testing.T) {
	dir := t.TempDir()
	chunkSize := int64(32 * 1024)
	totalChunks := 8
	payload := make([]byte, 0, int(chunkSize)*totalChunks)
	for i := 0; i < totalChunks; i++ {
		payload = append(payload, bytes.Repeat([]byte{byte('A' + i)}, int(chunkSize))...)
	}
	filePath := filepath.Join(dir, "ordered.bin")
	if err := os.WriteFile(filePath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var completedOrder []int
	var assembled []byte

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/upload_chunk.php" {
			http.NotFound(w, r)
			return
		}
		if r.ContentLength <= 0 {
			t.Errorf("expected explicit Content-Length, got %d", r.ContentLength)
		}
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		chunkNo := -1
		var chunkData []byte
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			data, _ := io.ReadAll(p)
			if p.FormName() == "chunk" {
				for _, b := range data {
					if b >= '0' && b <= '9' {
						chunkNo = int(b - '0')
					}
				}
			} else if p.FormName() == "file" {
				chunkData = data
			}
		}
		// Introduce slight delay on early chunks to prove later chunks wait instead of overtaking.
		if chunkNo <= 2 {
			time.Sleep(25 * time.Millisecond)
		}
		mu.Lock()
		completedOrder = append(completedOrder, chunkNo)
		assembled = append(assembled, chunkData...)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		res := UploadResult{Status: 0}
		if chunkNo == totalChunks-1 {
			res.URL = "https://50.gigafile.nu/final"
			res.DelKey = "1234"
		}
		_ = json.NewEncoder(w).Encode(res)
	}))
	defer srv.Close()

	srvHost := strings.TrimPrefix(srv.URL, "https://")
	u := &Uploader{
		FilePath:   filePath,
		UploadName: "ordered.bin",
		Client:     srv.Client(),
		Lifetime:   150,
		Server:     srvHost,
		ChunkSize:  chunkSize,
		Workers:    4,
	}
	res, err := u.Upload(context.Background())
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	if res.URL != "https://50.gigafile.nu/final" {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantOrder := []int{0, 1, 2, 3, 4, 5, 6, 7}
	if !reflect.DeepEqual(completedOrder, wantOrder) {
		t.Fatalf("chunks arrived out of order: got %v, want %v", completedOrder, wantOrder)
	}
	if !bytes.Equal(assembled, payload) {
		t.Fatalf("assembled bytes mismatch: got %d, want %d", len(assembled), len(payload))
	}
}

func TestRenewReusesMatchingTempFile(t *testing.T) {
	tempBase := t.TempDir()
	itemDir := filepath.Join(tempBase, TempDirName, "01")
	if err := os.MkdirAll(itemDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachedPayload := []byte("cached-content")
	if err := os.WriteFile(filepath.Join(itemDir, "cached.bin"), cachedPayload, 0o644); err != nil {
		t.Fatal(err)
	}

	var dlGets int32
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/download.php":
				if req.URL.Query().Get("file") == "old1" {
					atomic.AddInt32(&dlGets, 1)
				}
				h := make(http.Header)
				h.Set("Content-Disposition", `attachment; filename="cached.bin"`)
				h.Set("Content-Length", "14")
				return &http.Response{
					StatusCode: 200,
					Header:     h,
					Body:       io.NopCloser(errorOnRead("download body must not be read when reusing cache")),
					Request:    req,
				}, nil
			case "/upload_chunk.php":
				body, _ := json.Marshal(UploadResult{URL: "https://50.gigafile.nu/new1", DelKey: "5678", Status: 0})
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader(body)),
					Request:    req,
				}, nil
			case "/new1":
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`<span id="dl">cached.bin</span><span class="dl_size">14 B</span>`)),
					Request:    req,
				}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
			}
		}),
	}

	results, _, err := Renew(context.Background(), Options{
		Client:    client,
		Files:     []FileInfo{{Name: "cached.bin", SizeStr: "14 B", FileID: "old1"}},
		PageURL:   "https://28.gigafile.nu/page",
		Lifetime:  150,
		MultiMode: "separate",
		Server:    "50.gigafile.nu",
		Verify:    true,
		TempBase:  tempBase,
	})
	if err != nil {
		t.Fatalf("renew with cache failed: %v", err)
	}
	if len(results) != 1 || results[0].URL != "https://50.gigafile.nu/new1" {
		t.Fatalf("unexpected results: %+v", results)
	}
	if atomic.LoadInt32(&dlGets) != 1 {
		t.Fatalf("expected exactly 1 probe request, got %d", dlGets)
	}
}

type errorOnRead string

func (e errorOnRead) Read([]byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
