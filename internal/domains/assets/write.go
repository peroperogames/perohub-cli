package assets

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/peroperogames/perohub-cli/internal/executor"
	"github.com/peroperogames/perohub-cli/internal/output"
	"github.com/peroperogames/perohub-cli/internal/resolver"
)

// ConfirmableWrite 封装 CreateHub 目录/回收站写操作的通用两阶段 Preview -> ConfirmToken 执行器。
// 遵循 CreateHub 协议约束：不发送 Idempotency-Key；结果未知时提示刷新核对，绝不静默重试。
func executeCreateWrite(ctx context.Context, exec *executor.Executor, opID string, body map[string]any, previewExtra any, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		stored, err := exec.ConfirmStore.LoadAndVerify(confirmToken)
		if err != nil {
			return nil, nil, err
		}
		if stored.OperationID != opID {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "confirm_operation_mismatch",
				fmt.Sprintf("确认凭据绑定的是操作 %q，不能用于 %q", stored.OperationID, opID), "")
		}
		res, err := exec.Invoke(ctx, executor.Request{
			OperationID:  opID,
			PathParams:   stored.PathParams,
			QueryParams:  stored.QueryParams,
			Body:         stored.Body,
			Account:      account,
			ConfirmToken: confirmToken,
		})
		if err != nil {
			return nil, nil, err
		}
		var data any
		_ = json.Unmarshal(res.Data, &data)
		return res, data, nil
	}

	_, err := exec.Invoke(ctx, executor.Request{
		OperationID:  opID,
		Body:         body,
		Account:      account,
		DryRun:       true,
		PreviewExtra: previewExtra,
	})
	return nil, nil, err
}

// Mkdir 在指定父目录（或项目根目录）下创建新目录（须经 exit 10 预览确认）。
func Mkdir(ctx context.Context, exec *executor.Executor, projectInput string, parentID int64, name string, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		return executeCreateWrite(ctx, exec, "create.directory.create", nil, nil, false, confirmToken, account)
	}
	if strings.TrimSpace(name) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_name", "请通过 --name 指定新目录名称", "")
	}
	if parentID <= 0 {
		if strings.TrimSpace(projectInput) == "" {
			return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_parent", "请通过 --parent-id 或 --project 指定父目录", "")
		}
		pid, _, err := resolver.ResolveProjectID(ctx, exec, "createhub", projectInput, account)
		if err != nil {
			return nil, nil, err
		}
		parentID = parseInt64(pid)
	}
	return executeCreateWrite(ctx, exec, "create.directory.create", map[string]any{
		"name":   strings.TrimSpace(name),
		"parent": parentID,
	}, map[string]any{"action": "mkdir", "parentDirId": parentID, "name": strings.TrimSpace(name)}, dryRun, confirmToken, account)
}

// RenameDir 重命名指定 CreateHub 目录（须经 exit 10 预览确认）。
func RenameDir(ctx context.Context, exec *executor.Executor, dirID int64, newName string, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		return executeCreateWrite(ctx, exec, "create.directory.modify", nil, nil, false, confirmToken, account)
	}
	if dirID <= 0 || strings.TrimSpace(newName) == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_rename_params", "请提供有效的 --dir-id 与 --name", "")
	}
	return executeCreateWrite(ctx, exec, "create.directory.modify", map[string]any{
		"id":   dirID,
		"name": strings.TrimSpace(newName),
	}, map[string]any{"action": "rename_dir", "dirId": dirID, "newName": strings.TrimSpace(newName)}, dryRun, confirmToken, account)
}

// MoveDir 将指定目录移动到目标父目录（须经 exit 10 预览确认）。
func MoveDir(ctx context.Context, exec *executor.Executor, dirID, targetDirID int64, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		return executeCreateWrite(ctx, exec, "create.directory.move", nil, nil, false, confirmToken, account)
	}
	if dirID <= 0 || targetDirID <= 0 {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_move_params", "请提供有效的 --dir-id 与 --target-dir-id", "")
	}
	return executeCreateWrite(ctx, exec, "create.directory.move", map[string]any{
		"dir_id":        dirID,
		"target_dir_id": targetDirID,
	}, map[string]any{"action": "move_dir", "dirId": dirID, "targetDirId": targetDirID}, dryRun, confirmToken, account)
}

// CopyDir 复制目录结构或目录及资源到目标父目录（须经 exit 10 预览确认）。
func CopyDir(ctx context.Context, exec *executor.Executor, dirIDs []int64, targetDirID int64, mode string, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		return executeCreateWrite(ctx, exec, "create.directory.copy", nil, nil, false, confirmToken, account)
	}
	if len(dirIDs) == 0 || targetDirID <= 0 {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_copy_params", "请提供至少一个 --dir-id 与有效的 --target-dir-id", "")
	}
	m := strings.TrimSpace(mode)
	if m == "" {
		m = "structure"
	}
	if m != "structure" && m != "structure_resource" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "invalid_copy_mode",
			fmt.Sprintf("不支持的复制模式 %q，仅支持 structure 或 structure_resource", m), "")
	}
	return executeCreateWrite(ctx, exec, "create.directory.copy", map[string]any{
		"dir_ids":       dirIDs,
		"target_dir_id": targetDirID,
		"mode":          m,
	}, map[string]any{"action": "copy_dir", "dirIds": dirIDs, "targetDirId": targetDirID, "mode": m}, dryRun, confirmToken, account)
}

// Trash 将指定作品（kind=file -> object_type=1）或目录（kind=dir -> object_type=2）移入回收站（须经 exit 10 预览确认）。
func Trash(ctx context.Context, exec *executor.Executor, objectID, kind string, dryRun bool, confirmToken, account string) (*executor.Result, any, error) {
	if strings.TrimSpace(confirmToken) != "" && !dryRun {
		return executeCreateWrite(ctx, exec, "create.recycle_bin.trash", nil, nil, false, confirmToken, account)
	}
	oid := strings.TrimSpace(objectID)
	if oid == "" {
		return nil, nil, output.NewError(output.ExitValidation, "validation", "missing_object_id", "请通过 --id 指定要移入回收站的作品或目录 ID", "")
	}
	var objType int
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "file", "asset", "artwork":
		objType = 1
	case "dir", "folder", "directory":
		objType = 2
	default:
		return nil, nil, output.NewError(output.ExitValidation, "validation", "invalid_trash_type",
			fmt.Sprintf("请通过 --type 明确指定 file 或 dir，当前为 %q", kind), "")
	}
	return executeCreateWrite(ctx, exec, "create.recycle_bin.trash", map[string]any{
		"object_id":   oid,
		"object_type": objType,
	}, map[string]any{"action": "move_to_recycle_bin", "objectId": oid, "objectType": objType, "kind": kind}, dryRun, confirmToken, account)
}
