package download

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/peroperogames/perohub-cli/internal/output"
)

const ManifestFileName = "manifest.json"

// ManifestEntry 记录落盘文件的校验和、版本与来源（严禁记录任何签名 URL）。
type ManifestEntry struct {
	FileID          string `json:"fileId"`
	ProjectID       string `json:"projectId,omitempty"`
	DirID           string `json:"dirId,omitempty"`
	Title           string `json:"title,omitempty"`
	VersionTs       int64  `json:"versionTs"`
	Variant         string `json:"variant"` // original | preview
	RelativePath    string `json:"relativePath"`
	SizeBytes       int64  `json:"sizeBytes"`
	SHA256          string `json:"sha256"`
	ChecksumSource  string `json:"checksumSource"` // local_computed | remote_md5_verified
	RemoteMD5       string `json:"remoteMd5,omitempty"`
	DownloadedAt    string `json:"downloadedAt"`
	RedactedHostRef string `json:"sourceHost,omitempty"`
}

// Manifest 保存整个输出目录的增量拉取索引（可被美术工具、Unity 或 Agent 直接消费）。
type Manifest struct {
	SchemaVersion int                      `json:"schemaVersion"`
	UpdatedAt     string                   `json:"updatedAt"`
	Entries       map[string]ManifestEntry `json:"entries"` // key: relativePath
}

// LoadManifest 读取输出目录中已有的 manifest.json。
func LoadManifest(outRoot string) (*Manifest, error) {
	p := filepath.Join(outRoot, ManifestFileName)
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Manifest{SchemaVersion: 1, Entries: map[string]ManifestEntry{}}, nil
		}
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析现有 manifest.json 失败: %w", err)
	}
	if m.Entries == nil {
		m.Entries = map[string]ManifestEntry{}
	}
	return &m, nil
}

// SaveManifest 原子写入 manifest.json（确保不含签名 URL）。
func SaveManifest(outRoot string, m *Manifest) error {
	if err := os.MkdirAll(outRoot, 0o755); err != nil {
		return err
	}
	m.SchemaVersion = 1
	m.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(outRoot, ".manifest-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(outRoot, ManifestFileName)); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Downloader 是完全独立的无 Bearer 文件下载客户端，内置可信域名白名单与路径安全护栏。
type Downloader struct {
	HTTPClient        *http.Client
	AllowedHosts      []string
	AllowInsecureHTTP bool
}

// New 创建独立无认证下载客户端。
func New(httpClient *http.Client, allowedHosts []string, allowInsecureHTTP bool) *Downloader {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	return &Downloader{
		HTTPClient:        httpClient,
		AllowedHosts:      allowedHosts,
		AllowInsecureHTTP: allowInsecureHTTP,
	}
}

// ItemSpec 描述单个待下载文件任务。
type ItemSpec struct {
	FileID             string
	ProjectID          string
	DirID              string
	Title              string
	VersionTs          int64
	Variant            string // original | preview
	URL                string
	RelativePath       string
	TrustedExpectedMD5 string // 仅在单文件最新版本且来源可信时才传，历史/多文件资产须置空
}

// ItemResult 描述单个文件的拉取结果。
type ItemResult struct {
	Status string         `json:"status"` // downloaded | skipped_unchanged | dry_run
	Entry  *ManifestEntry `json:"entry,omitempty"`
	Reason string         `json:"reason,omitempty"`
}

// ValidateDownloadURL 校验下载地址协议与域名白名单。
func (d *Downloader) ValidateDownloadURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, output.NewError(output.ExitValidation, "validation", "invalid_download_url",
			"资源下载地址无效", "")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	isLoopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if scheme != "https" {
		if !(scheme == "http" && (d.AllowInsecureHTTP || isLoopback)) {
			return nil, output.NewError(output.ExitError, "security", "insecure_download_url",
				fmt.Sprintf("下载地址 %s 必须使用 HTTPS", output.RedactURL(rawURL)), "")
		}
	}
	if len(d.AllowedHosts) > 0 && !hostAllowed(host, d.AllowedHosts) {
		return nil, output.NewError(output.ExitPermission, "security", "untrusted_download_host",
			fmt.Sprintf("下载域名 %q 不在可信白名单 %v 中，已拒绝下载", host, d.AllowedHosts),
			"如 CDN 域名已更新，请核实后在 Profile 的 allowedDownloadHosts 中添加")
	}
	return u, nil
}

func hostAllowed(host string, allowed []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, entry := range allowed {
		rule := strings.ToLower(strings.TrimSpace(entry))
		if rule == "" {
			continue
		}
		if host == rule || strings.HasSuffix(host, "."+rule) {
			return true
		}
	}
	return false
}

// SafeJoinInsideRoot 将相对路径安全解析到 outRoot 内，拒绝路径穿越、绝对路径以及任何逃逸根录的符号链接。
func SafeJoinInsideRoot(outRoot, relPath string) (absTarget string, cleanRel string, err error) {
	if strings.TrimSpace(outRoot) == "" {
		return "", "", output.NewError(output.ExitValidation, "validation", "empty_out_dir", "输出目录 --out 不能为空", "")
	}
	absRoot, err := filepath.Abs(outRoot)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return "", "", err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", "", err
	}

	raw := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	if raw == "" || strings.HasPrefix(raw, "/") || filepath.IsAbs(raw) {
		return "", "", output.NewError(output.ExitValidation, "security", "path_traversal_blocked",
			fmt.Sprintf("拒绝绝对路径或空相对路径: %q", relPath), "")
	}
	// 检查 Windows 盘符风格前缀（如 C:foo）
	if len(raw) >= 2 && raw[1] == ':' {
		return "", "", output.NewError(output.ExitValidation, "security", "path_traversal_blocked",
			fmt.Sprintf("拒绝带盘符的路径: %q", relPath), "")
	}
	cleaned := filepath.Clean(filepath.FromSlash(raw))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", "", output.NewError(output.ExitValidation, "security", "path_traversal_blocked",
			fmt.Sprintf("检测到路径穿越 %q，已拒绝落盘", relPath), "")
	}

	candidate := filepath.Join(realRoot, cleaned)
	relCheck, err := filepath.Rel(realRoot, candidate)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", "", output.NewError(output.ExitValidation, "security", "path_traversal_blocked",
			fmt.Sprintf("目标路径 %q 逃逸出输出根目录，已拒绝", relPath), "")
	}

	// 逐级检查已存在的父目录和目标文件本身是否存在逃逸符号链接
	parts := strings.Split(filepath.ToSlash(cleaned), "/")
	cur := realRoot
	for _, seg := range parts {
		cur = filepath.Join(cur, seg)
		fi, lErr := os.Lstat(cur)
		if lErr != nil {
			if errors.Is(lErr, os.ErrNotExist) {
				break
			}
			return "", "", lErr
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			resolved, rErr := filepath.EvalSymlinks(cur)
			if rErr != nil {
				return "", "", output.NewError(output.ExitPermission, "security", "symlink_escape_blocked",
					fmt.Sprintf("拒绝写入符号链接路径 %q", relPath), "")
			}
			relSym, relErr := filepath.Rel(realRoot, resolved)
			if relErr != nil || relSym == ".." || strings.HasPrefix(relSym, ".."+string(filepath.Separator)) {
				return "", "", output.NewError(output.ExitPermission, "security", "symlink_escape_blocked",
					fmt.Sprintf("检测到符号链接逃逸出输出根目录（%q），已拒绝写入", relPath), "")
			}
			// 即便指向根目录内部，默认也拒绝通过符号链接覆盖目标文件
			return "", "", output.NewError(output.ExitPermission, "security", "symlink_target_blocked",
				fmt.Sprintf("目标路径包含符号链接 %q，已拒绝写入", relPath), "")
		}
	}

	return candidate, filepath.ToSlash(cleaned), nil
}

// Fetch 执行单文件增量判定、安全下载、校验与原子落盘。
func (d *Downloader) Fetch(ctx context.Context, outRoot string, manifest *Manifest, item ItemSpec, force, dryRun bool) (*ItemResult, error) {
	parsedURL, err := d.ValidateDownloadURL(item.URL)
	if err != nil {
		return nil, err
	}
	targetPath, cleanRel, err := SafeJoinInsideRoot(outRoot, item.RelativePath)
	if err != nil {
		return nil, err
	}

	// 1. 本地已有文件检查：未修改且版本一致则增量跳过；被本地修改则默认拒绝覆盖！
	if fi, statErr := os.Stat(targetPath); statErr == nil {
		if fi.IsDir() {
			return nil, output.NewError(output.ExitError, "conflict", "target_is_directory",
				fmt.Sprintf("目标路径 %q 已存在且为目录，无法覆盖写入", cleanRel), "")
		}
		existingSHA, hErr := fileSHA256(targetPath)
		if hErr != nil {
			return nil, hErr
		}
		prev, tracked := manifest.Entries[cleanRel]
		if tracked && prev.FileID == item.FileID && prev.VersionTs == item.VersionTs &&
			prev.Variant == item.Variant && prev.SHA256 == existingSHA {
			cp := prev
			return &ItemResult{
				Status: "skipped_unchanged",
				Entry:  &cp,
				Reason: "本地文件与 manifest 记录的同版本 SHA-256 一致，已增量跳过（不上报下载审计）",
			}, nil
		}
		if !force {
			if tracked && prev.SHA256 != existingSHA {
				return nil, output.NewError(output.ExitError, "conflict", "local_file_modified",
					fmt.Sprintf("本地文件 %q 已被修改（当前 SHA-256 与 manifest 记录不一致），已拒绝覆盖", cleanRel),
					"如需强制覆盖本地修改，请显式追加 --force")
			}
			if !tracked {
				return nil, output.NewError(output.ExitError, "conflict", "untracked_file_exists",
					fmt.Sprintf("本地文件 %q 已存在且未由 manifest 托管，已拒绝覆盖", cleanRel),
					"请更换输出目录或显式追加 --force 覆盖")
			}
		}
	}

	if dryRun {
		return &ItemResult{
			Status: "dry_run",
			Entry: &ManifestEntry{
				FileID:          item.FileID,
				ProjectID:       item.ProjectID,
				DirID:           item.DirID,
				Title:           item.Title,
				VersionTs:       item.VersionTs,
				Variant:         item.Variant,
				RelativePath:    cleanRel,
				RedactedHostRef: parsedURL.Hostname(),
			},
		}, nil
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return nil, err
	}

	// 2. 发起无 Bearer、重定向逐跳校验白名单的 HTTP GET
	client := *d.HTTPClient
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("下载重定向次数过多")
		}
		if _, vErr := d.ValidateDownloadURL(req.URL.String()); vErr != nil {
			return vErr
		}
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, item.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, output.NewError(output.ExitError, "network", "download_failed",
			fmt.Sprintf("下载文件 %s 失败: %v", cleanRel, err), "")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, output.NewError(output.ExitError, "upstream", "download_http_error",
			fmt.Sprintf("下载文件 %s 返回 HTTP %d（来源主机：%s）", cleanRel, resp.StatusCode, parsedURL.Hostname()), "")
	}

	// 3. 流式写入同目录临时文件并同步计算 SHA-256（与可选可信 MD5），中断自动清理临时文件
	tmp, err := os.CreateTemp(filepath.Dir(targetPath), ".perohub-dl-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	shaHasher := sha256.New()
	md5Hasher := md5.New()
	mw := io.MultiWriter(tmp, shaHasher, md5Hasher)
	written, copyErr := io.Copy(mw, resp.Body)
	if copyErr != nil {
		_ = tmp.Close()
		return nil, output.NewError(output.ExitError, "network", "download_interrupted",
			fmt.Sprintf("下载文件 %s 中断（已清理临时文件，未破坏目标路径）: %v", cleanRel, copyErr), "")
	}
	if resp.ContentLength > 0 && written != resp.ContentLength {
		_ = tmp.Close()
		return nil, output.NewError(output.ExitError, "network", "download_truncated",
			fmt.Sprintf("下载文件 %s 长度不完整（期望 %d 字节，实际 %d 字节），已丢弃临时文件", cleanRel, resp.ContentLength, written), "")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}

	localSHA := hex.EncodeToString(shaHasher.Sum(nil))
	localMD5 := hex.EncodeToString(md5Hasher.Sum(nil))
	checksumSource := "local_computed"
	remoteMD5 := ""
	if expected := strings.ToLower(strings.TrimSpace(item.TrustedExpectedMD5)); expected != "" {
		if localMD5 != expected {
			return nil, output.NewError(output.ExitError, "upstream", "checksum_mismatch",
				fmt.Sprintf("文件 %s 远端 MD5 校验失败（期望 %s，实际 %s），已丢弃临时文件", cleanRel, expected, localMD5), "")
		}
		checksumSource = "remote_md5_verified"
		remoteMD5 = expected
	}

	// 4. 校验完成后原子重命名落盘
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return nil, err
	}
	cleanup = false

	entry := ManifestEntry{
		FileID:          item.FileID,
		ProjectID:       item.ProjectID,
		DirID:           item.DirID,
		Title:           item.Title,
		VersionTs:       item.VersionTs,
		Variant:         item.Variant,
		RelativePath:    cleanRel,
		SizeBytes:       written,
		SHA256:          localSHA,
		ChecksumSource:  checksumSource,
		RemoteMD5:       remoteMD5,
		DownloadedAt:    time.Now().UTC().Format(time.RFC3339),
		RedactedHostRef: parsedURL.Hostname(),
	}
	manifest.Entries[cleanRel] = entry
	return &ItemResult{Status: "downloaded", Entry: &entry}, nil
}

// SanitizeFilename 清理远端作品名中的路径分隔符与不安全字符，防止拼出路径穿越文件名。
func SanitizeFilename(name string) string {
	s := strings.TrimSpace(name)
	replacer := strings.NewReplacer("/", "_", "\\", "_", "\x00", "", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	s = replacer.Replace(s)
	s = strings.Trim(s, ". ")
	if s == "" {
		return "asset"
	}
	return s
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
