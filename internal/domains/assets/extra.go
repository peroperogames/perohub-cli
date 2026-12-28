package assets

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
	"github.com/peroperogames/perohub-cli/internal/resolver"
)

// DirTreeNode 表示 CreateHub 目录树节点。
type DirTreeNode struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	ParentID    string        `json:"parentId,omitempty"`
	ChildCount  int           `json:"childCount"`
	FileCount   int           `json:"fileCount"`
	Children    []DirTreeNode `json:"children,omitempty"`
}

// Tree 递归读取 CreateHub 目录树（默认最大深度 3，防超大项目树无限遍历）。
func Tree(ctx context.Context, exec *executor.Executor, projectInput, dirID string, maxDepth int, account string) (*executor.Result, *DirTreeNode, error) {
	if maxDepth <= 0 {
		maxDepth = 3
	}
	if maxDepth > 8 {
		maxDepth = 8
	}
	rootID := strings.TrimSpace(dirID)
	rootName := ""
	if rootID == "" {
		pid, pname, err := resolver.ResolveProjectID(ctx, exec, "createhub", projectInput, account)
		if err != nil {
			return nil, nil, err
		}
		rootID = pid
		rootName = pname
	}
	if rootName == "" {
		rootName = "dir:" + rootID
	}

	var lastRes *executor.Result
	var walk func(parentID string, depth int) ([]DirTreeNode, error)
	walk = func(parentID string, depth int) ([]DirTreeNode, error) {
		if depth > maxDepth {
			return nil, nil
		}
		res, err := exec.Invoke(ctx, executor.Request{
			OperationID: "create.directory.list",
			QueryParams: map[string][]string{"parent": {parentID}},
			Account:     account,
		})
		if err != nil {
			return nil, err
		}
		lastRes = res
		var payload struct {
			Dirs []struct {
				ID         FlexID `json:"id"`
				Parent     FlexID `json:"parent"`
				Name       string `json:"name"`
				ChildNum   int    `json:"child_num"`
				AllFileNum int    `json:"all_file_num"`
			} `json:"dirs"`
		}
		if err := json.Unmarshal(res.Data, &payload); err != nil {
			return nil, err
		}
		nodes := make([]DirTreeNode, 0, len(payload.Dirs))
		for _, d := range payload.Dirs {
			node := DirTreeNode{
				ID:         d.ID.String(),
				Name:       d.Name,
				ParentID:   parentID,
				ChildCount: d.ChildNum,
				FileCount:  d.AllFileNum,
			}
			if d.ChildNum > 0 && depth < maxDepth {
				children, cErr := walk(d.ID.String(), depth+1)
				if cErr != nil {
					return nil, cErr
				}
				node.Children = children
			}
			nodes = append(nodes, node)
		}
		return nodes, nil
	}

	children, err := walk(rootID, 1)
	if err != nil {
		return nil, nil, err
	}
	root := &DirTreeNode{
		ID:         rootID,
		Name:       rootName,
		ChildCount: len(children),
		Children:   children,
	}
	return lastRes, root, nil
}

// SearchOptions 配置 assets +search（支持作品关键词、目录关键词或以图搜图）。
type SearchOptions struct {
	Keyword   string
	Kind      string // file | dir
	ImagePath string
	Project   string
	Page      int
	Size      int
	Account   string
}

// Search 执行 CreateHub 作品/目录搜索或以图搜图（multipart 只读 POST）。
func Search(ctx context.Context, exec *executor.Executor, opts SearchOptions) (*executor.Result, any, error) {
	if strings.TrimSpace(opts.ImagePath) != "" {
		if _, err := os.Stat(opts.ImagePath); err != nil {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "image_not_found",
				fmt.Sprintf("以图搜图图片文件不存在: %s", opts.ImagePath), "")
		}
		form := map[string]string{}
		if opts.Page > 0 {
			form["page"] = strconv.Itoa(opts.Page)
		}
		if opts.Size > 0 {
			form["size"] = strconv.Itoa(opts.Size)
		}
		res, err := exec.Invoke(ctx, executor.Request{
			OperationID: "create.search_artwork_by_image",
			FormFields:  form,
			FormFiles:   map[string]string{"image": opts.ImagePath},
			Account:     opts.Account,
		})
		if err != nil {
			return nil, nil, err
		}
		var out any
		_ = json.Unmarshal(res.Data, &out)
		return res, out, nil
	}

	kw := strings.TrimSpace(opts.Keyword)
	if kw == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_search_input",
			"请提供 --keyword <关键词> 或 --image <本地图片路径>", "")
	}
	query := map[string][]string{"keyword": {kw}}
	if opts.Page > 0 {
		query["page"] = []string{strconv.Itoa(opts.Page)}
	}
	if opts.Size > 0 {
		query["size"] = []string{strconv.Itoa(opts.Size)}
	}
	if strings.TrimSpace(opts.Project) != "" {
		pid, _, err := resolver.ResolveProjectID(ctx, exec, "createhub", opts.Project, opts.Account)
		if err != nil {
			return nil, nil, err
		}
		query["project_id"] = []string{pid}
		query["root_ids"] = []string{pid}
	}

	opID := "create.search.file_keyword"
	if strings.EqualFold(strings.TrimSpace(opts.Kind), "dir") || strings.EqualFold(strings.TrimSpace(opts.Kind), "folder") {
		opID = "create.search.folder_keyword"
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: opID,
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

// Tags 查询、搜索 CreateHub 标签或获取项目最近使用的标签。
func Tags(ctx context.Context, exec *executor.Executor, projectInput, searchKeyword string, recent bool, account string) (*executor.Result, any, error) {
	query := map[string][]string{}
	opID := "create.tag.list"
	if recent {
		opID = "create.tag.get_recent_tags"
	} else if strings.TrimSpace(searchKeyword) != "" {
		opID = "create.tag.search"
		query["keyword"] = []string{strings.TrimSpace(searchKeyword)}
	}
	if strings.TrimSpace(projectInput) != "" {
		pid, _, err := resolver.ResolveProjectID(ctx, exec, "createhub", projectInput, account)
		if err != nil {
			return nil, nil, err
		}
		query["project_id"] = []string{pid}
		query["root_id"] = []string{pid}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: opID,
		QueryParams: query,
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Scores 查询作品 v2 双维度评分详情（视觉表现 + 内容表达）。
func Scores(ctx context.Context, exec *executor.Executor, fileID string, versionTs int64, account string) (*executor.Result, any, error) {
	id := strings.TrimSpace(fileID)
	if id == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_file_id", "请通过 --id 指定作品 ID", "")
	}
	query := map[string][]string{"file_id": {id}}
	if versionTs > 0 {
		query["version_ts"] = []string{strconv.FormatInt(versionTs, 10)}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: "create.score_v2.get_version_detail",
		QueryParams: query,
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// RecycleBin 查看 CreateHub 回收站目录分类或回收站文件列表。
func RecycleBin(ctx context.Context, exec *executor.Executor, projectInput string, dirsOnly bool, page, size int, account string) (*executor.Result, any, error) {
	opID := "create.recycle_bin.get_file"
	query := map[string][]string{}
	if dirsOnly {
		opID = "create.recycle_bin.categorized_dir"
	} else {
		if page > 0 {
			query["page"] = []string{strconv.Itoa(page)}
		}
		if size > 0 {
			query["size"] = []string{strconv.Itoa(size)}
		}
		if strings.TrimSpace(projectInput) != "" {
			pid, _, err := resolver.ResolveProjectID(ctx, exec, "createhub", projectInput, account)
			if err != nil {
				return nil, nil, err
			}
			query["root_id"] = []string{pid}
		}
	}
	res, err := exec.Invoke(ctx, executor.Request{
		OperationID: opID,
		QueryParams: query,
		Account:     account,
	})
	if err != nil {
		return nil, nil, err
	}
	var out any
	_ = json.Unmarshal(res.Data, &out)
	return res, out, nil
}

// Restore 从 CreateHub 回收站恢复文件或目录（须经 exit 10 Preview-Bound confirmToken）。
func Restore(ctx context.Context, exec *executor.Executor, recycleID, targetDirID int64, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		return executeCreateWrite(ctx, exec, "create.recycle_bin.restore_file", nil, nil, false, confirmToken, account)
	}
	if recycleID <= 0 {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_recycle_id", "请通过 --id 指定回收站条目 ID", "")
	}
	body := map[string]any{"id": recycleID}
	if targetDirID > 0 {
		body["dir_id"] = targetDirID
	}
	return executeCreateWrite(ctx, exec, "create.recycle_bin.restore_file", body,
		map[string]any{"action": "restore_from_recycle_bin", "id": recycleID, "targetDirId": targetDirID},
		dryRun, confirmToken, account)
}

// UploadSingle 通过 multipart/form-data 直传单个文件至 CreateHub 临时存储（自动算 MD5，exit 10 绑定本地文件精确 SHA-256）。
func UploadSingle(ctx context.Context, exec *executor.Executor, filePath string, fileType int, customMD5 string, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		stored, err := exec.ConfirmStore.LoadAndVerify(confirmToken)
		if err != nil {
			return nil, nil, err
		}
		if stored.OperationID != "create.multipart_upload.upload_single" {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "confirm_operation_mismatch",
				fmt.Sprintf("确认凭据绑定的是操作 %q，不能用于 assets +upload-single", stored.OperationID), "")
		}
		res, err := exec.Invoke(ctx, executor.Request{
			OperationID:  "create.multipart_upload.upload_single",
			FormFields:   stored.FormFields,
			FormFiles:    stored.FormFiles,
			Account:      account,
			ConfirmToken: confirmToken,
		})
		if err != nil {
			return nil, nil, err
		}
		var out any
		_ = json.Unmarshal(res.Data, &out)
		return res, out, nil
	}

	p := strings.TrimSpace(filePath)
	if p == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_file", "请通过 --file 指定待上传的本地文件路径", "")
	}
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "invalid_file",
			fmt.Sprintf("无法读取待上传文件 %q", p), "")
	}
	md5Hex := strings.TrimSpace(customMD5)
	if md5Hex == "" {
		md5Hex, err = computeFileMD5(p)
		if err != nil {
			return nil, nil, err
		}
	}
	fields := map[string]string{
		"md5":  md5Hex,
		"type": strconv.Itoa(fileType),
	}
	_, err = exec.Invoke(ctx, executor.Request{
		OperationID: "create.multipart_upload.upload_single",
		FormFields:  fields,
		FormFiles:   map[string]string{"file": p},
		Account:     account,
		DryRun:      true,
		PreviewExtra: map[string]any{
			"file":      p,
			"sizeBytes": fi.Size(),
			"md5":       md5Hex,
			"fileType":  fileType,
		},
	})
	return nil, nil, err
}

func computeFileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
