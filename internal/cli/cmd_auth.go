package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/peroperogames/perohub-cli/internal/auth"
	hostdom "github.com/peroperogames/perohub-cli/internal/domains/host"
	"github.com/peroperogames/perohub-cli/internal/output"
)

func newAuthCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "管理独立 Perohub CLI OAuth 会话（静态回执页登录 / 跨机导出导入）",
	}
	cmd.AddCommand(
		newAuthLoginCmd(deps, flags),
		newAuthStatusCmd(deps, flags),
		newAuthLogoutCmd(deps, flags),
		newAuthQRCodeCmd(deps, flags),
		newAuthHandoffExportCmd(deps, flags),
		newAuthImportCmd(deps, flags),
	)
	return cmd
}

func newAuthLoginCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var (
		remote            bool
		noWait            bool
		waitOnly          bool
		manualOnly        bool
		completeStdin     bool
		remoteCallbackURL string
		noBrowser         bool
		includeQR         bool
		timeoutSec        int
	)
	cmd := &cobra.Command{
		Use:   "login",
		Short: "登录 Perohub 并建立独立 CLI 会话（默认自动加密回传免复制，支持 --no-wait/--wait 与 --complete-stdin 兜底）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			profile, err := rt.exec.Profile()
			if err != nil {
				return err
			}
			if timeoutSec <= 0 {
				timeoutSec = 300
			}

			// 手动兜底第 2 步：从 stdin 读取一次性 phcode_ 回执并换取独立 sid 会话
			if completeStdin {
				raw, rErr := io.ReadAll(io.LimitReader(deps.Stdin, 64*1024))
				if rErr != nil {
					return rErr
				}
				cred, cErr := rt.authMgr.CompleteRemoteLogin(cmd.Context(), profile, string(raw))
				if cErr != nil {
					return cErr
				}
				return rt.writeOK(nil, map[string]any{
					"loggedIn":    true,
					"mode":        "receipt_complete",
					"account":     cred.Account,
					"userId":      cred.UserID,
					"displayName": cred.DisplayName,
					"sid":         cred.SID,
					"expiresAt":   time.Unix(cred.ExpiresAt, 0).UTC().Format(time.RFC3339),
				}, nil, nil)
			}

			// 自动轮询第 2 步：等待由 --no-wait 发起的端到端加密中转槽完成
			if waitOnly {
				waitCtx, cancel := context.WithTimeout(cmd.Context(), time.Duration(timeoutSec)*time.Second)
				defer cancel()
				cred, wErr := rt.authMgr.WaitRelayLogin(waitCtx, profile, true)
				if wErr != nil {
					return wErr
				}
				return rt.writeOK(nil, map[string]any{
					"loggedIn":    true,
					"mode":        "relay_auto",
					"account":     cred.Account,
					"userId":      cred.UserID,
					"displayName": cred.DisplayName,
					"sid":         cred.SID,
					"expiresAt":   time.Unix(cred.ExpiresAt, 0).UTC().Format(time.RFC3339),
				}, nil, nil)
			}

			// 两步授权第 1 步（面向 AI Agent / Codex / OpenChamber，--remote 作为 --no-wait 兼容别名）
			if remote || noWait {
				startRes, sErr := rt.authMgr.StartRemoteLoginWithOptions(cmd.Context(), profile, remoteCallbackURL, rt.account, includeQR, !manualOnly)
				if sErr != nil {
					return sErr
				}
				return rt.writeOK(nil, startRes, nil, nil)
			}

			// 默认一键登录模式：优先自动端到端加密中转（点完授权自动完成，零复制粘贴）；若服务端暂不支持自动降级手动回执
			startRes, sErr := rt.authMgr.StartRemoteLoginWithOptions(cmd.Context(), profile, remoteCallbackURL, rt.account, includeQR, !manualOnly)
			if sErr != nil {
				return sErr
			}
			fmt.Fprintf(deps.Stderr, "请在浏览器中打开以下链接完成 Perohub 独立 CLI 登录：\n%s\n", startRes.AuthURL)
			if includeQR && startRes.QRText != "" {
				fmt.Fprintln(deps.Stderr, startRes.QRText)
			}
			if !noBrowser {
				openFn := deps.OpenBrowser
				if openFn == nil {
					openFn = openSystemBrowser
				}
				_ = openFn(startRes.AuthURL)
			}

			if startRes.RelayEnabled {
				fmt.Fprintln(deps.Stderr, "等待飞书授权完成（在浏览器点击同意后将自动完成登录，无需复制回执）...")
				waitCtx, cancel := context.WithTimeout(cmd.Context(), time.Duration(timeoutSec)*time.Second)
				defer cancel()
				cred, wErr := rt.authMgr.WaitRelayLogin(waitCtx, profile, true)
				if wErr != nil {
					return wErr
				}
				return rt.writeOK(nil, map[string]any{
					"loggedIn":    true,
					"mode":        "relay_auto",
					"account":     cred.Account,
					"userId":      cred.UserID,
					"displayName": cred.DisplayName,
					"sid":         cred.SID,
					"expiresAt":   time.Unix(cred.ExpiresAt, 0).UTC().Format(time.RFC3339),
				}, nil, nil)
			}

			if !startRes.RelayEnabled && !manualOnly && startRes.RelayFallbackReason != "" {
				fmt.Fprintf(deps.Stderr, "提示：自动免复制登录中转槽创建失败（原因：%s），已降级为手动回执模式。\n", startRes.RelayFallbackReason)
			}
			fmt.Fprint(deps.Stderr, "完成飞书授权后，请复制回执页中的一次性回执（phcode_...）粘贴到此处并按回车：")
			receiptLine, rErr := readReceiptLine(deps.Stdin)
			if rErr != nil {
				return rErr
			}
			cred, cErr := rt.authMgr.CompleteRemoteLogin(cmd.Context(), profile, receiptLine)
			if cErr != nil {
				return cErr
			}
			return rt.writeOK(nil, map[string]any{
				"loggedIn":    true,
				"mode":        "receipt_interactive",
				"account":     cred.Account,
				"userId":      cred.UserID,
				"displayName": cred.DisplayName,
				"sid":         cred.SID,
				"expiresAt":   time.Unix(cred.ExpiresAt, 0).UTC().Format(time.RFC3339),
			}, nil, nil)
		},
	}
	cmd.Flags().BoolVar(&remote, "remote", false, "兼容参数：等同 --no-wait，输出授权链接后立即退出")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "输出授权链接与二维码后立即退出，供 --wait（自动）或 --complete-stdin（手动）完成换票")
	cmd.Flags().BoolVar(&waitOnly, "wait", false, "轮询等待 --no-wait 发起的自动加密中转登录完成（无需复制回执）")
	cmd.Flags().BoolVar(&manualOnly, "manual", false, "跳过自动加密中转，强制使用手动复制 phcode_ 回执流程")
	cmd.Flags().BoolVar(&completeStdin, "complete-stdin", false, "从 stdin 读取独立静态回执页的一次性回执并换取独立会话")
	cmd.Flags().StringVar(&remoteCallbackURL, "remote-callback-url", "", "可选：覆盖飞书白名单已登记的独立静态回执页 URL（默认 <hostOrigin>/cli-auth/callback，禁止 /auth/callback）")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "不自动拉起系统浏览器")
	cmd.Flags().BoolVar(&includeQR, "qr", true, "在输出中附带终端二维码")
	cmd.Flags().IntVar(&timeoutSec, "timeout", 300, "自动等待授权完成的超时秒数")
	return cmd
}

func newAuthStatusCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var verify bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "查看当前环境的 CLI 登录态与多账号隔离状态",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			profile, err := rt.exec.Profile()
			if err != nil {
				return err
			}
			source := auth.SourceFromProfile(profile)
			all, err := rt.authMgr.Store.ListForSource(source)
			if err != nil {
				return err
			}
			accounts := make([]map[string]any, 0, len(all))
			for _, c := range all {
				accounts = append(accounts, map[string]any{
					"account":     c.Account,
					"userId":      c.UserID,
					"displayName": c.DisplayName,
					"sid":         c.SID,
					"generation":  c.Generation,
					"expiresAt":   time.Unix(c.ExpiresAt, 0).UTC().Format(time.RFC3339),
					"invalidated": c.Invalidated,
				})
			}

			selected, rErr := rt.authMgr.Store.Resolve(source, rt.account)
			data := map[string]any{
				"profile":        profile.Name,
				"hostOrigin":     profile.HostWebOrigin,
				"peroUserUrl":    profile.PeroUserURL,
				"credentialDir":  rt.credDir,
				"loggedIn":       rErr == nil && selected != nil && !selected.Invalidated,
				"accountCount":   len(all),
				"accounts":       accounts,
				"selectedError":  "",
			}
			if rErr != nil {
				data["selectedError"] = rErr.Error()
			}
			if selected != nil {
				data["activeAccount"] = map[string]any{
					"account":     selected.Account,
					"userId":      selected.UserID,
					"displayName": selected.DisplayName,
					"sid":         selected.SID,
					"generation":  selected.Generation,
					"expiresAt":   time.Unix(selected.ExpiresAt, 0).UTC().Format(time.RFC3339),
					"invalidated": selected.Invalidated,
				}
				if verify && !selected.Invalidated {
					uid, name, _, vErr := rt.authMgr.VerifySelf(cmd.Context(), profile, selected.Token)
					data["verified"] = vErr == nil
					if vErr == nil {
						data["verifiedUser"] = map[string]any{"userId": uid, "displayName": name}
					} else {
						data["verifyError"] = vErr.Error()
					}
				}
			}
			return rt.writeOK(nil, data, nil, nil)
		},
	}
	cmd.Flags().BoolVar(&verify, "verify", false, "实时调用 pero-user /v1/user 复核当前令牌")
	return cmd
}

func newAuthLogoutCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "退出并撤销当前独立 CLI 会话",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			profile, err := rt.exec.Profile()
			if err != nil {
				return err
			}
			account, err := rt.authMgr.Logout(cmd.Context(), profile, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(nil, map[string]any{
				"loggedOut": true,
				"account":   account,
				"profile":   profile.Name,
			}, nil, nil)
		},
	}
}

func newAuthQRCodeCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var (
		rawURL string
		outPNG string
	)
	cmd := &cobra.Command{
		Use:   "qrcode",
		Short: "将授权链接渲染为终端二维码或 PNG 图片（供手机飞书扫码）",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			if strings.TrimSpace(rawURL) == "" {
				return output.NewError(output.ExitValidation, "validation", "missing_url", "请通过 --url 指定需要编码的授权链接", "")
			}
			qrText, err := auth.RenderQRCodeText(rawURL)
			if err != nil {
				return err
			}
			data := map[string]any{
				"url":    output.RedactURL(rawURL),
				"qrText": qrText,
			}
			if strings.TrimSpace(outPNG) != "" {
				if err := auth.WriteQRCodePNG(rawURL, outPNG, 320); err != nil {
					return err
				}
				data["pngPath"] = outPNG
			}
			return rt.writeOK(nil, data, nil, nil)
		},
	}
	cmd.Flags().StringVar(&rawURL, "url", "", "待渲染的授权 URL")
	cmd.Flags().StringVar(&outPNG, "out", "", "可选：输出 PNG 二维码文件路径")
	return cmd
}

func newAuthHandoffExportCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var (
		remoteCallbackURL string
		noBrowser         bool
		includeQR         bool
		manualOnly        bool
		timeoutSec        int
	)
	cmd := &cobra.Command{
		Use:   "handoff-export",
		Short: "签发一个全新独立会话并输出 JSON（不落本机盘），供远端 auth import --stdin 导入",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			profile, err := rt.exec.Profile()
			if err != nil {
				return err
			}
			if timeoutSec <= 0 {
				timeoutSec = 300
			}

			startRes, err := rt.authMgr.StartRemoteLoginWithOptions(cmd.Context(), profile, remoteCallbackURL, rt.account, includeQR, !manualOnly)
			if err != nil {
				return err
			}
			fmt.Fprintf(deps.Stderr, "请完成一次全新的飞书授权（专供远端独立会话，不与本机共享）：\n%s\n", startRes.AuthURL)
			if includeQR && startRes.QRText != "" {
				fmt.Fprintln(deps.Stderr, startRes.QRText)
			}
			if !noBrowser {
				openFn := deps.OpenBrowser
				if openFn == nil {
					openFn = openSystemBrowser
				}
				_ = openFn(startRes.AuthURL)
			}

			var cred *auth.StoredCredential
			if startRes.RelayEnabled {
				fmt.Fprintln(deps.Stderr, "等待飞书授权完成（同意后将自动签发 handoff JSON，无需复制回执）...")
				waitCtx, cancel := context.WithTimeout(cmd.Context(), time.Duration(timeoutSec)*time.Second)
				defer cancel()
				// saveToStore=false：绝不落本机盘，保证远端独占该独立 sid
				cred, err = rt.authMgr.WaitRelayLogin(waitCtx, profile, false)
			} else {
				if !manualOnly && startRes.RelayFallbackReason != "" {
					fmt.Fprintf(deps.Stderr, "提示：自动免复制登录中转槽创建失败（原因：%s），已降级为手动回执模式。\n", startRes.RelayFallbackReason)
				}
				fmt.Fprint(deps.Stderr, "完成授权后，请复制回执页中的一次性回执（phcode_...）粘贴到此处并按回车：")
				receiptLine, rErr := readReceiptLine(deps.Stdin)
				if rErr != nil {
					return rErr
				}
				cred, err = rt.authMgr.CompleteRemoteLoginWithOptions(cmd.Context(), profile, receiptLine, false)
			}
			if err != nil {
				return err
			}
			env := auth.HandoffEnvelope{
				SchemaVersion: 1,
				Kind:          "perohub-cli-independent-handoff",
				Source:        cred.Source,
				Token:         cred.Token,
				UserID:        cred.UserID,
				DisplayName:   cred.DisplayName,
				SID:           cred.SID,
				ExportedAt:    time.Now().UTC().Format(time.RFC3339),
			}
			raw, err := json.Marshal(env)
			if err != nil {
				return err
			}
			cred.Token = ""
			_, err = fmt.Fprintln(deps.Stdout, string(raw))
			return err
		},
	}
	cmd.Flags().StringVar(&remoteCallbackURL, "remote-callback-url", "", "可选：覆盖飞书白名单已登记的独立静态回执页 URL（默认 <hostOrigin>/cli-auth/callback）")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "不自动拉起系统浏览器")
	cmd.Flags().BoolVar(&includeQR, "qr", true, "在输出中附带终端二维码")
	cmd.Flags().BoolVar(&manualOnly, "manual", false, "跳过自动加密中转，强制使用手动复制回执流程")
	cmd.Flags().IntVar(&timeoutSec, "timeout", 300, "自动等待授权完成的超时秒数")
	return cmd
}

func readReceiptLine(r io.Reader) (string, error) {
	br := bufio.NewReader(io.LimitReader(r, 64*1024))
	line, err := br.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func newAuthImportCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "从 stdin 导入由本机 auth handoff-export 生成的独立 CLI 会话（禁止命令行参数传 Token）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !fromStdin {
				return output.NewError(output.ExitValidation, "validation", "stdin_required",
					"为防止令牌进入 shell 历史与进程列表，必须显式传 --stdin 从标准输入读取 handoff JSON", "")
			}
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			profile, err := rt.exec.Profile()
			if err != nil {
				return err
			}
			raw, err := io.ReadAll(io.LimitReader(deps.Stdin, 64*1024))
			if err != nil {
				return err
			}
			cred, err := rt.authMgr.ImportHandoff(cmd.Context(), profile, string(raw), rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(nil, map[string]any{
				"imported":    true,
				"account":     cred.Account,
				"userId":      cred.UserID,
				"displayName": cred.DisplayName,
				"sid":         cred.SID,
				"expiresAt":   time.Unix(cred.ExpiresAt, 0).UTC().Format(time.RFC3339),
			}, nil, nil)
		},
	}
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "从标准输入读取 handoff JSON")
	return cmd
}

func newWhoamiCmd(deps Deps, flags *GlobalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "查询当前登录成员在 Perohub 底座的身份、管理员角色与可进入模块",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(deps, flags)
			if err != nil {
				return err
			}
			res, data, err := hostdom.Me(cmd.Context(), rt.exec, rt.account)
			if err != nil {
				return err
			}
			return rt.writeOK(res, data, nil, nil)
		},
	}
}

func openSystemBrowser(targetURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", targetURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	default:
		return exec.Command("xdg-open", targetURL).Start()
	}
}
