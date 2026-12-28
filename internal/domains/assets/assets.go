package assets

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
	"github.com/peroperogames/perohub-cli/internal/resolver"
)

// FlexID 兼容旧 CreateHub 接口中数字或字符串混用的 ID 字段。
type FlexID string

func (f *FlexID) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(s, "\"") {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		*f = FlexID(strings.TrimSpace(str))
		return nil
	}
	*f = FlexID(s)
	return nil
}

func (f FlexID) String() string { return string(f) }

func (f FlexID) Int64() int64 {
	n, _ := strconv.ParseInt(string(f), 10, 64)
	return n
}

// ResourceFile 对应 CreateHub 作品内的单文件描述。
type ResourceFile struct {
	AwID        FlexID `json:"aw_id"`
	VersionTs   FlexID `json:"version_ts"`
	Name        string `json:"name"`
	Ext         string `json:"ext"`
	Size        int64  `json:"size"`
	URL         string `json:"url"`
	SampleURL   string `json:"sample_url"`
	CoverSample string `json:"cover_sample"`
}

// HistoryEntry 对应 metadata.history_info 条目。
type HistoryEntry struct {
	AwID           FlexID `json:"aw_id"`
	VersionTs      FlexID `json:"version_ts"`
	VersionNameSub string `json:"version_name_sub"`
}

// ResourceMetadata 对应 CreateHub 作品元数据。
type ResourceMetadata struct {
	FileID      FlexID         `json:"file_id"`
	DirID       FlexID         `json:"dir_id"`
	FileExt     string         `json:"file_ext"`
	Size        int64          `json:"size"`
	MD5         string         `json:"md5"`
	HistoryInfo []HistoryEntry `json:"history_info"`
	DirInfo     *struct {
		ID   FlexID `json:"id"`
		Root FlexID `json:"root"`
		Name string `json:"name"`
	} `json:"dir_info"`
}

// ArtworkRow 对应 CreateHub 列表或详情返回的作品对象。
type ArtworkRow struct {
	ID              FlexID            `json:"id"`
	Root            FlexID            `json:"root"`
	DirID           FlexID            `json:"dir_id"`
	Title           string            `json:"title"`
	Description     string            `json:"description"`
	Type            int               `json:"type"`
	IsShortcut      bool              `json:"is_shortcut"`
	IsShortCut      bool              `json:"is_short_cut"`
	ShortcutFileID  FlexID            `json:"shortcut_file_id"`
	TargetFileID    FlexID            `json:"target_file_id"`
	Files           []ResourceFile    `json:"files"`
	FileHistoryInfo []HistoryEntry    `json:"file_history_info"`
	Metadata        *ResourceMetadata `json:"metadata"`
}

func (r *ArtworkRow) isShortcut() bool {
	return r.IsShortcut || r.IsShortCut
}

func (r *ArtworkRow) resolvedTargetID() string {
	if t := firstNonEmpty(r.TargetFileID.String(), r.ShortcutFileID.String()); t != "" && t != "0" {
		return t
	}
	if r.isShortcut() {
		for _, f := range populatedFiles(r.Files) {
			if f.AwID.String() != "" && f.AwID.String() != "0" && f.AwID.String() != r.ID.String() {
				return f.AwID.String()
			}
		}
		if r.Metadata != nil && r.Metadata.FileID.String() != "" && r.Metadata.FileID.String() != "0" && r.Metadata.FileID.String() != r.ID.String() {
			return r.Metadata.FileID.String()
		}
	}
	return ""
}

// AssetSummary 是面向 Agent 与非技术同事的统一资源摘要（绝不暴露签名 URL）。
type AssetSummary struct {
	ID             string `json:"id"`
	ProjectID      string `json:"projectId,omitempty"`
	DirID          string `json:"dirId,omitempty"`
	Title          string `json:"title"`
	Extension      string `json:"extension,omitempty"`
	VersionTs      int64  `json:"versionTs"`
	VersionCount   int    `json:"versionCount"`
	VersionNameSub string `json:"versionNameSub,omitempty"`
	FileCount      int    `json:"fileCount"`
	SizeBytes      int64  `json:"sizeBytes"`
	IsShortcut     bool   `json:"isShortcut,omitempty"`
	TargetFileID   string `json:"targetFileId,omitempty"`
}

// ListOptions 配置 assets +list。
type ListOptions struct {
	Project   string
	DirID     string
	Recursive bool
	Keyword   string
	Exts      []string
	Tags      []string
	Page      int
	Size      int
	Account   string
}

// ListResult 是 assets +list 的返回结构。
type ListResult struct {
	ProjectID string         `json:"projectId,omitempty"`
	DirID     string         `json:"dirId"`
	Page      int            `json:"page"`
	TotalSize int            `json:"totalSize"`
	Assets    []AssetSummary `json:"assets"`
}

// List 查询 CreateHub 指定项目/目录下的作品列表，并校验返回项的项目与目录归属一致性。
func List(ctx context.Context, exec *executor.Executor, opts ListOptions) (*executor.Result, *ListResult, error) {
	var projectID string
	if strings.TrimSpace(opts.Project) != "" {
		pid, _, err := resolver.ResolveProjectID(ctx, exec, "createhub", opts.Project, opts.Account)
		if err != nil {
			return nil, nil, err
		}
		projectID = pid
	}
	dirID := strings.TrimSpace(opts.DirID)
	if dirID == "" {
		dirID = projectID
	}
	if dirID == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_dir_or_project",
			"请提供 --project <项目名或ID> 或 --dir-id <目录ID>", "")
	}
	page := opts.Page
	if page <= 0 {
		page = 1
	}
	size := opts.Size
	if size <= 0 {
		size = 50
	}
	query := map[string][]string{
		"dir_id":              {dirID},
		"page":                {strconv.Itoa(page)},
		"size":                {strconv.Itoa(size)},
		"get_child_dir_files": {strconv.FormatBool(opts.Recursive)},
	}
	if strings.TrimSpace(opts.Keyword) != "" {
		query["keyword"] = []string{strings.TrimSpace(opts.Keyword)}
	}
	if len(opts.Exts) > 0 {
		query["file_type"] = normalizeExtList(opts.Exts)
	}
	if len(opts.Tags) > 0 {
		query["tags"] = opts.Tags
	}

	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "create.artwork.list",
		QueryParams: query,
		Account:     opts.Account,
	})
	if err != nil {
		return nil, nil, err
	}
	var payload struct {
		Creates   []ArtworkRow `json:"creates"`
		TotalSize int          `json:"total_size"`
		Page      int          `json:"page"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, nil, fmt.Errorf("解析 CreateHub 资源列表失败: %w", err)
	}
	if payload.Page != 0 && payload.Page != page {
		return nil, nil, output.NewError(output.ExitError, "upstream", "page_mismatch",
			fmt.Sprintf("CreateHub 返回页码（%d）与请求页码（%d）不一致", payload.Page, page), "")
	}

	summaries := make([]AssetSummary, 0, len(payload.Creates))
	for _, row := range payload.Creates {
		if err := validateOwnership(&row, projectID, dirID, opts.Recursive); err != nil {
			return nil, nil, err
		}
		summaries = append(summaries, summarizeArtwork(&row))
	}
	total := payload.TotalSize
	if total == 0 {
		total = len(summaries)
	}
	return res, &ListResult{
		ProjectID: projectID,
		DirID:     dirID,
		Page:      page,
		TotalSize: total,
		Assets:    summaries,
	}, nil
}

// InfoOptions 配置 assets +info。
type InfoOptions struct {
	FileID           string
	Project          string
	VersionTs        int64
	IncludeShortcuts bool
	Account          string
}

// InfoResult 展示作品详情与版本清单（不含签名 URL）。
type InfoResult struct {
	Asset     AssetSummary   `json:"asset"`
	Versions  []HistoryEntry `json:"versions"`
	Shortcuts []any          `json:"shortcuts,omitempty"`
}

// Info 获取单个 CreateHub 作品详情、历史版本及可选快捷方式列表。
func Info(ctx context.Context, exec *executor.Executor, opts InfoOptions) (*executor.Result, *InfoResult, error) {
	fileID := strings.TrimSpace(opts.FileID)
	if fileID == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_file_id", "请通过 --id 指定作品 ID", "")
	}
	var expectedRoot string
	if strings.TrimSpace(opts.Project) != "" {
		pid, _, err := resolver.ResolveProjectID(ctx, exec, "createhub", opts.Project, opts.Account)
		if err != nil {
			return nil, nil, err
		}
		expectedRoot = pid
	}

	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "create.artwork.get",
		QueryParams: map[string][]string{"id": {fileID}},
		Account:     opts.Account,
	})
	if err != nil {
		return nil, nil, err
	}
	var payload struct {
		Create ArtworkRow `json:"create"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		return nil, nil, fmt.Errorf("解析作品详情失败: %w", err)
	}
	if payload.Create.ID.String() != "" && payload.Create.ID.String() != fileID {
		return nil, nil, output.NewError(output.ExitError, "upstream", "artwork_id_mismatch",
			fmt.Sprintf("返回作品 ID（%s）与请求 ID（%s）不符", payload.Create.ID, fileID), "")
	}
	if err := validateOwnership(&payload.Create, expectedRoot, "", true); err != nil {
		return nil, nil, err
	}

	versions := collectVersions(&payload.Create)
	summary := summarizeArtwork(&payload.Create)
	info := &InfoResult{
		Asset:    summary,
		Versions: versions,
	}

	if opts.IncludeShortcuts {
		scRes, scErr := exec.Invoke(ctx, executor.Request{
			OperationID: "create.artwork.shortcuts",
			QueryParams: map[string][]string{"file_id": {fileID}},
			Account:     opts.Account,
		})
		if scErr == nil {
			var scPayload struct {
				Shortcuts []any `json:"shortcuts"`
			}
			if json.Unmarshal(scRes.Data, &scPayload) == nil {
				info.Shortcuts = scPayload.Shortcuts
			}
		}
	}
	return res, info, nil
}

// PullOptions 配置 assets +pull。
type PullOptions struct {
	Project            string
	DirID              string
	FileID             string
	Recursive          bool
	Exts               []string
	Tags               []string
	Keyword            string
	VersionTs          int64 // 0 表示最新版本
	Variant            string // original | preview
	OutDir             string
	Force              bool
	DryRun             bool
	Limit              int
	Account            string
	DownloadHTTPClient *http.Client
}

// PullRecord 描述单个文件的拉取与审计结果。
type PullRecord struct {
	FileID       string                  `json:"fileId"`
	Title        string                  `json:"title"`
	VersionTs    int64                   `json:"versionTs"`
	Variant      string                  `json:"variant"`
	Status       string                  `json:"status"` // downloaded | skipped_unchanged | dry_run | aborted_anomaly
	AuditStatus  string                  `json:"auditStatus,omitempty"` // reported | skipped | anomaly_100710 | dry_run
	RelativePath string                  `json:"relativePath"`
	Entry        *download.ManifestEntry `json:"entry,omitempty"`
	Reason       string                  `json:"reason,omitempty"`
}

// PullSummary 是 assets +pull 的完整执行汇总。
type PullSummary struct {
	OutDir         string       `json:"outDir"`
	ManifestPath   string       `json:"manifestPath"`
	Variant        string       `json:"variant"`
	DryRun         bool         `json:"dryRun"`
	Downloaded     int          `json:"downloaded"`
	Skipped        int          `json:"skipped"`
	Aborted        int          `json:"aborted"`
	AnomalyTripped bool         `json:"anomalyTripped"`
	Records        []PullRecord `json:"records"`
}

// Pull 拉取单个或批量 CreateHub 资产到本地安全目录，执行强制审计上报与 100710 异常预警熔断。
func Pull(ctx context.Context, exec *executor.Executor, opts PullOptions) (*executor.Result, *PullSummary, error) {
	if strings.TrimSpace(opts.OutDir) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_out_dir",
			"请通过 --out <目标目录> 明确指定输出根目录", "")
	}
	variant := strings.ToLower(strings.TrimSpace(opts.Variant))
	if variant == "" {
		variant = "original"
	}
	if variant != "original" && variant != "preview" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "invalid_variant",
			fmt.Sprintf("不支持的 --variant %q，仅支持 original 或 preview", opts.Variant), "")
	}

	profile, err := exec.Profile()
	if err != nil {
		return nil, nil, err
	}
	manifest, err := download.LoadManifest(opts.OutDir)
	if err != nil {
		return nil, nil, err
	}

	var expectedRoot string
	if strings.TrimSpace(opts.Project) != "" {
		pid, _, pErr := resolver.ResolveProjectID(ctx, exec, "createhub", opts.Project, opts.Account)
		if pErr != nil {
			return nil, nil, pErr
		}
		expectedRoot = pid
	}

	// 1. 收集待拉取作品 ID 列表（支持单作品或目录批量）
	var targetIDs []string
	var lastExecRes *executor.Result
	if strings.TrimSpace(opts.FileID) != "" {
		targetIDs = []string{strings.TrimSpace(opts.FileID)}
	} else {
		dirID := strings.TrimSpace(opts.DirID)
		if dirID == "" {
			dirID = expectedRoot
		}
		if dirID == "" {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_target",
				"请指定 --id <作品ID> 或 --project / --dir-id", "")
		}
		page := 1
		limit := opts.Limit
		if limit <= 0 {
			limit = 200
		}
		for len(targetIDs) < limit {
			lRes, lData, lErr := List(ctx, exec, ListOptions{
				Project:   expectedRoot,
				DirID:     dirID,
				Recursive: opts.Recursive,
				Keyword:   opts.Keyword,
				Exts:      opts.Exts,
				Tags:      opts.Tags,
				Page:      page,
				Size:      50,
				Account:   opts.Account,
			})
			if lErr != nil {
				return nil, nil, lErr
			}
			lastExecRes = lRes
			if len(lData.Assets) == 0 {
				break
			}
			for _, a := range lData.Assets {
				id := a.ID
				// 快捷方式自动解析指向真实作品 ID，避免拉空壳
				if a.IsShortcut && a.TargetFileID != "" {
					id = a.TargetFileID
				}
				targetIDs = append(targetIDs, id)
				if len(targetIDs) >= limit {
					break
				}
			}
			if len(targetIDs) >= lData.TotalSize || len(lData.Assets) < 50 {
				break
			}
			page++
		}
	}

	// 2. 逐个获取作品详情与目标版本文件，展开具体下载计划并检测同名冲突
	type plannedDownload struct {
		spec           download.ItemSpec
		dirIDInt       int64
		versionNameSub string
		fileExt        string
	}
	var plan []plannedDownload
	seenPaths := map[string]string{} // relativePath -> fileId

	for _, id := range targetIDs {
		detailRes, err := exec.Invoke(ctx, executor.Request{
			OperationID: "create.artwork.get",
			QueryParams: map[string][]string{"id": {id}},
			Account:     opts.Account,
		})
		if err != nil {
			return nil, nil, err
		}
		lastExecRes = detailRes
		var detailPayload struct {
			Create ArtworkRow `json:"create"`
		}
		if err := json.Unmarshal(detailRes.Data, &detailPayload); err != nil {
			return nil, nil, fmt.Errorf("解析作品 %s 详情失败: %w", id, err)
		}
		row := detailPayload.Create
		// 快捷方式二次重定向至真实作品（兼容 is_short_cut 与 embedded files[].aw_id）
		if row.isShortcut() {
			if realID := row.resolvedTargetID(); realID != "" && realID != id {
				realRes, rErr := exec.Invoke(ctx, executor.Request{
					OperationID: "create.artwork.get",
					QueryParams: map[string][]string{"id": {realID}},
					Account:     opts.Account,
				})
				if rErr != nil {
					return nil, nil, rErr
				}
				lastExecRes = realRes
				var realPayload struct {
					Create ArtworkRow `json:"create"`
				}
				if err := json.Unmarshal(realRes.Data, &realPayload); err != nil {
					return nil, nil, err
				}
				row = realPayload.Create
				id = realID
			}
		}

		if row.ID.String() != "" && row.ID.String() != id {
			return nil, nil, output.NewError(output.ExitError, "upstream", "artwork_id_mismatch",
				fmt.Sprintf("作品详情返回 ID（%s）与请求 ID（%s）不一致", row.ID, id), "")
		}
		if err := validateOwnership(&row, expectedRoot, "", true); err != nil {
			return nil, nil, err
		}

		files := populatedFiles(row.Files)
		versionTs := latestVersionTs(&row)
		isHistorical := false
		if opts.VersionTs > 0 && opts.VersionTs != versionTs {
			isHistorical = true
			histRes, hErr := exec.Invoke(ctx, executor.Request{
				OperationID: "create.artwork.history",
				QueryParams: map[string][]string{
					"file_id":    {id},
					"version_ts": {strconv.FormatInt(opts.VersionTs, 10)},
				},
				Account: opts.Account,
			})
			if hErr != nil {
				return nil, nil, hErr
			}
			lastExecRes = histRes
			var histPayload struct {
				FileID    FlexID         `json:"file_id"`
				VersionTs FlexID         `json:"version_ts"`
				Files     []ResourceFile `json:"files"`
			}
			if err := json.Unmarshal(histRes.Data, &histPayload); err != nil {
				return nil, nil, fmt.Errorf("解析历史版本失败: %w", err)
			}
			if histPayload.FileID.String() != "" && histPayload.FileID.String() != id {
				return nil, nil, output.NewError(output.ExitError, "upstream", "history_file_id_mismatch",
					fmt.Sprintf("历史版本返回 file_id=%s 与请求 %s 不符", histPayload.FileID, id), "")
			}
			if histPayload.VersionTs.Int64() != 0 && histPayload.VersionTs.Int64() != opts.VersionTs {
				return nil, nil, output.NewError(output.ExitError, "upstream", "history_version_mismatch",
					fmt.Sprintf("历史版本返回 version_ts=%d 与请求 %d 不符", histPayload.VersionTs.Int64(), opts.VersionTs), "")
			}
			files = populatedFiles(histPayload.Files)
			versionTs = opts.VersionTs
		}

		for idx, f := range files {
			if f.AwID.String() != "" && f.AwID.String() != "0" && f.AwID.String() != id {
				return nil, nil, output.NewError(output.ExitError, "upstream", "file_owner_mismatch",
					fmt.Sprintf("作品 %s 中的文件声明归属 aw_id=%s，已拒绝下载", id, f.AwID), "")
			}
			if opts.VersionTs > 0 && f.VersionTs.Int64() != 0 && f.VersionTs.Int64() != opts.VersionTs {
				return nil, nil, output.NewError(output.ExitError, "upstream", "file_version_mismatch",
					fmt.Sprintf("作品 %s 文件版本 %d 与请求版本 %d 不符", id, f.VersionTs.Int64(), opts.VersionTs), "")
			}
			targetURL := strings.TrimSpace(f.URL)
			if variant == "preview" {
				targetURL = firstNonEmpty(f.SampleURL, f.CoverSample)
			}
			if targetURL == "" {
				continue
			}
			ext := strings.TrimPrefix(strings.ToLower(firstNonEmpty(f.Ext, artworkExt(&row))), ".")
			if len(opts.Exts) > 0 && ext != "" && !extMatches(ext, opts.Exts) {
				continue
			}

			var baseName string
			if variant == "original" && strings.TrimSpace(f.Name) != "" {
				// 优先采用 CreateHub 文件自身真实文件名（例如 Spine 资产 ext="spine" 但实际原件为 "grapefruit.zip"）
				baseName = download.SanitizeFilename(f.Name)
				if len(files) > 1 {
					fExt := filepath.Ext(baseName)
					stem := strings.TrimSuffix(baseName, fExt)
					baseName = fmt.Sprintf("%s_%d%s", stem, idx+1, fExt)
				}
			} else {
				baseName = download.SanitizeFilename(firstNonEmpty(row.Title, id))
				if len(files) > 1 {
					baseName = fmt.Sprintf("%s_%d", baseName, idx+1)
				}
				if ext != "" && !strings.HasSuffix(strings.ToLower(baseName), "."+ext) {
					baseName = baseName + "." + ext
				}
			}
			relPath := baseName
			if row.Metadata != nil && row.Metadata.DirInfo != nil && strings.TrimSpace(row.Metadata.DirInfo.Name) != "" {
				relPath = filepath.ToSlash(filepath.Join(download.SanitizeFilename(row.Metadata.DirInfo.Name), baseName))
			}

			// 同名冲突检测：同一批次两个不同作品落到同一相对路径时拒绝覆盖
			if prevID, exists := seenPaths[relPath]; exists && prevID != id {
				return nil, nil, output.NewError(output.ExitError, "conflict", "filename_collision",
					fmt.Sprintf("作品 %s 与作品 %s 映射到相同本地路径 %q，已拒绝静默覆盖", prevID, id, relPath),
					"请缩小拉取目录范围或分别指定不同 --out 目录")
			}
			seenPaths[relPath] = id

			// 仅对“单文件 + 最新版本 + 原件”才采用作品级 metadata.md5；历史版本与多文件资产绝不盲用！
			trustedMD5 := ""
			if !isHistorical && len(files) == 1 && variant == "original" && row.Metadata != nil {
				trustedMD5 = strings.TrimSpace(row.Metadata.MD5)
			}
			dirIDVal := artworkDirID(&row)
			plan = append(plan, plannedDownload{
				spec: download.ItemSpec{
					FileID:             id,
					ProjectID:          firstNonEmpty(row.Root.String(), expectedRoot),
					DirID:              dirIDVal,
					Title:              row.Title,
					VersionTs:          versionTs,
					Variant:            variant,
					URL:                targetURL,
					RelativePath:       relPath,
					TrustedExpectedMD5: trustedMD5,
				},
				dirIDInt:       parseInt64(dirIDVal),
				versionNameSub: versionLabelFor(&row, versionTs),
				fileExt:        ext,
			})
		}
	}

	// 3. 逐项执行独立无 Bearer 下载，并对实际下载项强制上报审计；遇 100710 立即熔断中止剩余批次
	dl := download.New(opts.DownloadHTTPClient, profile.AllowedDownloadHosts, profile.AllowInsecureHTTP)
	summary := &PullSummary{
		OutDir:       opts.OutDir,
		ManifestPath: filepath.Join(opts.OutDir, download.ManifestFileName),
		Variant:      variant,
		DryRun:       opts.DryRun,
		Records:      make([]PullRecord, 0, len(plan)),
	}
	var allWarnings []output.Warning
	if lastExecRes != nil {
		allWarnings = append(allWarnings, lastExecRes.Warnings...)
	}

	auditAction := "download_original_file"
	if variant == "preview" {
		auditAction = "copy_image"
	}

	for i, item := range plan {
		if summary.AnomalyTripped {
			summary.Aborted++
			summary.Records = append(summary.Records, PullRecord{
				FileID:       item.spec.FileID,
				Title:        item.spec.Title,
				VersionTs:    item.spec.VersionTs,
				Variant:      variant,
				Status:       "aborted_anomaly",
				RelativePath: item.spec.RelativePath,
				Reason:       "前序文件触发 CreateHub 100710 下载异常预警，剩余批次已自动中止",
			})
			continue
		}

		res, dErr := dl.Fetch(ctx, opts.OutDir, manifest, item.spec, opts.Force, opts.DryRun)
		if dErr != nil {
			if !opts.DryRun && summary.Downloaded > 0 {
				_ = download.SaveManifest(opts.OutDir, manifest)
			}
			return nil, nil, dErr
		}

		rec := PullRecord{
			FileID:       item.spec.FileID,
			Title:        item.spec.Title,
			VersionTs:    item.spec.VersionTs,
			Variant:      variant,
			Status:       res.Status,
			RelativePath: item.spec.RelativePath,
			Entry:        res.Entry,
			Reason:       res.Reason,
		}

		switch res.Status {
		case "skipped_unchanged":
			summary.Skipped++
			rec.AuditStatus = "skipped"
		case "dry_run":
			rec.AuditStatus = "dry_run"
		case "downloaded":
			summary.Downloaded++
			// 强制上报实际下载审计（增量跳过不报）
			auditRes, aErr := exec.Invoke(ctx, executor.Request{
				OperationID: "create.notify.download",
				Body: map[string]any{
					"file_id":          item.spec.FileID,
					"action":           auditAction,
					"dir_id":           item.dirIDInt,
					"version_ts":       item.spec.VersionTs,
					"version_name_sub": item.versionNameSub,
					"file_ext":         item.fileExt,
				},
				Account: opts.Account,
			})
			if aErr != nil {
				// 已落盘文件依然记入 manifest 避免重复下载，并把审计错误透明上报
				_ = download.SaveManifest(opts.OutDir, manifest)
				return nil, nil, aErr
			}
			lastExecRes = auditRes
			rec.AuditStatus = "reported"
			for _, w := range auditRes.Warnings {
				if w.Code == "create_download_anomaly" {
					summary.AnomalyTripped = true
					rec.AuditStatus = "anomaly_100710"
					allWarnings = append(allWarnings, w)
				}
			}
			// 及时落盘 manifest，保证后续文件中断或触发预警时已完成清单不丢失
			if err := download.SaveManifest(opts.OutDir, manifest); err != nil {
				return nil, nil, err
			}
		}
		summary.Records = append(summary.Records, rec)
		_ = i
	}

	if !opts.DryRun && summary.Downloaded > 0 {
		if err := download.SaveManifest(opts.OutDir, manifest); err != nil {
			return nil, nil, err
		}
	}

	if lastExecRes == nil {
		lastExecRes = &executor.Result{Profile: profile.Name}
	}
	lastExecRes.Warnings = dedupWarnings(allWarnings)
	return lastExecRes, summary, nil
}

func isSetID(v string) bool {
	s := strings.TrimSpace(v)
	return s != "" && s != "0"
}

func validateOwnership(row *ArtworkRow, expectedRoot, requestedDir string, recursive bool) error {
	// 对齐 modules/createhub/web/src/api/normalize.ts 的 checkRoot 规则：缺失或 0 表示未声明归属；显式非零冲突才拒绝。
	if isSetID(expectedRoot) {
		if isSetID(row.Root.String()) && row.Root.String() != expectedRoot {
			return output.NewError(output.ExitError, "upstream", "project_ownership_mismatch",
				fmt.Sprintf("作品 %s 声明项目 root=%s 与请求项目 %s 不符", row.ID, row.Root, expectedRoot), "")
		}
		if row.Metadata != nil && row.Metadata.DirInfo != nil &&
			isSetID(row.Metadata.DirInfo.Root.String()) && row.Metadata.DirInfo.Root.String() != expectedRoot {
			return output.NewError(output.ExitError, "upstream", "project_ownership_mismatch",
				fmt.Sprintf("作品 %s 元数据 dir_info.root=%s 与请求项目 %s 不符", row.ID, row.Metadata.DirInfo.Root, expectedRoot), "")
		}
	}
	if row.Metadata != nil && isSetID(row.Metadata.FileID.String()) && isSetID(row.ID.String()) &&
		!row.isShortcut() && row.Metadata.FileID.String() != row.ID.String() {
		return output.NewError(output.ExitError, "upstream", "metadata_file_id_mismatch",
			fmt.Sprintf("作品 %s 元数据 file_id=%s 与主键不一致", row.ID, row.Metadata.FileID), "")
	}
	if !recursive && isSetID(requestedDir) {
		dir := artworkDirID(row)
		if isSetID(dir) && dir != requestedDir {
			return output.NewError(output.ExitError, "upstream", "directory_mismatch",
				fmt.Sprintf("非递归查询目录 %s 却返回了目录 %s 下的作品 %s", requestedDir, dir, row.ID), "")
		}
	}
	return nil
}

func summarizeArtwork(row *ArtworkRow) AssetSummary {
	files := populatedFiles(row.Files)
	versions := collectVersions(row)
	var size int64
	if row.Metadata != nil && row.Metadata.Size > 0 {
		size = row.Metadata.Size
	} else if len(files) > 0 {
		size = files[0].Size
	}
	verTs := latestVersionTs(row)
	return AssetSummary{
		ID:             row.ID.String(),
		ProjectID:      row.Root.String(),
		DirID:          artworkDirID(row),
		Title:          row.Title,
		Extension:      artworkExt(row),
		VersionTs:      verTs,
		VersionCount:   maxInt(len(versions), len(files)),
		VersionNameSub: versionLabelFor(row, verTs),
		FileCount:      len(files),
		SizeBytes:      size,
		IsShortcut:     row.isShortcut(),
		TargetFileID:   row.resolvedTargetID(),
	}
}

func populatedFiles(files []ResourceFile) []ResourceFile {
	var out []ResourceFile
	for _, f := range files {
		if f.URL != "" || f.SampleURL != "" || f.CoverSample != "" || f.AwID != "" || f.VersionTs != "" {
			out = append(out, f)
		}
	}
	return out
}

func collectVersions(row *ArtworkRow) []HistoryEntry {
	if row.Metadata != nil && len(row.Metadata.HistoryInfo) > 0 {
		return row.Metadata.HistoryInfo
	}
	return row.FileHistoryInfo
}

func latestVersionTs(row *ArtworkRow) int64 {
	for _, f := range populatedFiles(row.Files) {
		if ts := f.VersionTs.Int64(); ts > 0 {
			return ts
		}
	}
	for _, h := range collectVersions(row) {
		if ts := h.VersionTs.Int64(); ts > 0 {
			return ts
		}
	}
	return 0
}

func versionLabelFor(row *ArtworkRow, ts int64) string {
	for _, h := range collectVersions(row) {
		if ts == 0 || h.VersionTs.Int64() == ts {
			if strings.TrimSpace(h.VersionNameSub) != "" {
				return strings.TrimSpace(h.VersionNameSub)
			}
		}
	}
	return ""
}

func artworkDirID(row *ArtworkRow) string {
	if row.Metadata != nil {
		if row.Metadata.DirInfo != nil && row.Metadata.DirInfo.ID != "" {
			return row.Metadata.DirInfo.ID.String()
		}
		if row.Metadata.DirID != "" {
			return row.Metadata.DirID.String()
		}
	}
	return row.DirID.String()
}

func artworkExt(row *ArtworkRow) string {
	if row.Metadata != nil && strings.TrimSpace(row.Metadata.FileExt) != "" {
		return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(row.Metadata.FileExt)), ".")
	}
	for _, f := range populatedFiles(row.Files) {
		if strings.TrimSpace(f.Ext) != "" {
			return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(f.Ext)), ".")
		}
	}
	return ""
}

func normalizeExtList(exts []string) []string {
	var out []string
	for _, e := range exts {
		for _, part := range strings.Split(e, ",") {
			p := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(part)), ".")
			if p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func extMatches(ext string, filter []string) bool {
	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	for _, f := range normalizeExtList(filter) {
		if ext == f {
			return true
		}
	}
	return false
}

func dedupWarnings(list []output.Warning) []output.Warning {
	seen := map[string]bool{}
	var out []output.Warning
	for _, w := range list {
		key := w.Code + "|" + w.Message
		if !seen[key] {
			seen[key] = true
			out = append(out, w)
		}
	}
	return out
}

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
