package music

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/download"
	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
)

// ListOptions 配置 music +list。
type ListOptions struct {
	DirID      int64
	All        bool
	Favorites  bool
	Todo       int
	FieldName  string
	FieldValue string
	Page       int
	Size       int
	Account    string
}

// List 查询 MusicHub 曲目列表。
func List(ctx context.Context, exec *executor.Executor, opts ListOptions) (*executor.Result, any, error) {
	query := map[string][]string{}
	if opts.Page > 0 {
		query["page"] = []string{strconv.Itoa(opts.Page)}
	}
	if opts.Size > 0 {
		query["size"] = []string{strconv.Itoa(opts.Size)}
	}
	if opts.DirID > 0 {
		query["dir_id"] = []string{strconv.FormatInt(opts.DirID, 10)}
	}
	if opts.All {
		query["all"] = []string{"true"}
	}
	if opts.Favorites {
		query["favorites"] = []string{"true"}
	}
	if opts.Todo > 0 {
		query["todo"] = []string{strconv.Itoa(opts.Todo)}
	}
	if strings.TrimSpace(opts.FieldName) != "" && strings.TrimSpace(opts.FieldValue) != "" {
		query["field_name"] = []string{strings.TrimSpace(opts.FieldName)}
		query["field_value"] = []string{strings.TrimSpace(opts.FieldValue)}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "music.list",
		QueryParams: query,
		Account:     opts.Account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Info 获取单首 MusicHub 曲目详情。
func Info(ctx context.Context, exec *executor.Executor, musicID, account string) (*executor.Result, map[string]any, error) {
	id := strings.TrimSpace(musicID)
	if id == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_music_id", "请通过 --id 指定曲目 ID", "")
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "music.info",
		QueryParams: map[string][]string{"id": {id}},
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// PullOptions 配置 music +pull。
type PullOptions struct {
	MusicID            string
	OutDir             string
	Kind               string // source | cover | lyrics | all
	Force              bool
	DryRun             bool
	Account            string
	DownloadHTTPClient *http.Client
}

// Pull 安全下载单首 MusicHub 曲目的音源/封面/歌词到本地目录（独立无 Bearer 下载 + SHA-256 manifest）。
func Pull(ctx context.Context, exec *executor.Executor, opts PullOptions) (*executor.Result, map[string]any, error) {
	if strings.TrimSpace(opts.OutDir) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_out_dir", "请通过 --out 指定输出根目录", "")
	}
	kind := strings.ToLower(strings.TrimSpace(opts.Kind))
	if kind == "" {
		kind = "source"
	}
	if kind != "source" && kind != "cover" && kind != "lyrics" && kind != "all" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "invalid_kind",
			fmt.Sprintf("不支持的 --kind %q，仅支持 source、cover、lyrics 或 all", opts.Kind), "")
	}
	res, data, err := Info(ctx, exec, opts.MusicID, opts.Account)
	if err != nil {
		return nil, nil, err
	}
	musicObj, _ := data["music"].(map[string]any)
	if musicObj == nil {
		musicObj = data
	}
	title := download.SanitizeFilename(firstStr(musicObj, "title", "name", "id"))
	if title == "" {
		title = "music_" + strings.TrimSpace(opts.MusicID)
	}

	type target struct {
		label string
		url   string
		ext   string
	}
	var targets []target
	collect := func(label, ext string, keys ...string) {
		if u := nestedStr(musicObj, keys...); u != "" {
			targets = append(targets, target{label: label, url: u, ext: ext})
		}
	}
	if kind == "source" || kind == "all" {
		collect("source", "wav", "source_url", "audio_url", "url")
		if files, ok := musicObj["files"].([]any); ok {
			for i, rawF := range files {
				if fm, ok := rawF.(map[string]any); ok {
					if u := firstStr(fm, "url"); u != "" {
						ext := strings.TrimPrefix(strings.ToLower(firstStr(fm, "ext")), ".")
						if ext == "" {
							ext = "audio"
						}
						targets = append(targets, target{label: fmt.Sprintf("source_%d", i+1), url: u, ext: ext})
					}
				}
			}
		}
	}
	if kind == "cover" || kind == "all" {
		collect("cover", "png", "cover", "cover_url")
	}
	if kind == "lyrics" || kind == "all" {
		collect("lyrics", "txt", "lyrics_url", "lyric_url")
	}

	if len(targets) == 0 {
		return nil, nil, output.NewError(output.ExitError, "not_found", "music_asset_url_missing",
			fmt.Sprintf("曲目 %s 未返回可下载的 %s 资源地址", opts.MusicID, kind), "")
	}

	profile, err := exec.Profile()
	if err != nil {
		return nil, nil, err
	}
	manifest, err := download.LoadManifest(opts.OutDir)
	if err != nil {
		return nil, nil, err
	}
	dl := download.New(opts.DownloadHTTPClient, profile.AllowedDownloadHosts, profile.AllowInsecureHTTP)

	var records []any
	downloaded := 0
	skipped := 0
	for _, t := range targets {
		relPath := filepath.ToSlash(filepath.Join(title, fmt.Sprintf("%s_%s.%s", title, t.label, t.ext)))
		itemRes, fErr := dl.Fetch(ctx, opts.OutDir, manifest, download.ItemSpec{
			FileID:       strings.TrimSpace(opts.MusicID),
			Title:        title,
			VersionTs:    1,
			Variant:      t.label,
			URL:          t.url,
			RelativePath: relPath,
		}, opts.Force, opts.DryRun)
		if fErr != nil {
			return nil, nil, fErr
		}
		if itemRes.Status == "downloaded" {
			downloaded++
		} else if itemRes.Status == "skipped_unchanged" {
			skipped++
		}
		records = append(records, itemRes)
	}
	if !opts.DryRun && downloaded > 0 {
		if err := download.SaveManifest(opts.OutDir, manifest); err != nil {
			return nil, nil, err
		}
	}
	return res, map[string]any{
		"musicId":      strings.TrimSpace(opts.MusicID),
		"outDir":       opts.OutDir,
		"manifestPath": filepath.Join(opts.OutDir, download.ManifestFileName),
		"downloaded":   downloaded,
		"skipped":      skipped,
		"records":      records,
	}, nil
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func nestedStr(m map[string]any, keys ...string) string {
	if s := firstStr(m, keys...); s != "" {
		return s
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		return firstStr(meta, keys...)
	}
	return ""
}
