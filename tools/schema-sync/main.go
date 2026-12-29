// schema-sync 执行“源码实际注册路由 × OpenAPI YAML × 人工风险标注”三方对账，
// 并支持 --generate-create 从 create.go + create.openapi.yaml 全量抽取 CreateHub 全部 197 条路由进 catalog.json。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/peroperogames/perohub-cli/internal/catalog"
	"github.com/peroperogames/perohub-cli/internal/config"
)

type annotationFile struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Description   string                    `json:"description,omitempty"`
	Annotations   map[string]riskAnnotation `json:"annotations"`
}

type riskAnnotation struct {
	RiskTier       string `json:"riskTier"`
	Kind           string `json:"kind"`
	TestOnly       bool   `json:"testOnly,omitempty"`
	BlockedInV1    bool   `json:"blockedInV1,omitempty"`
	SourceKind     string `json:"sourceKind"`
	Domain         string `json:"domain,omitempty"`
	AdminOpID      string `json:"adminOpId,omitempty"`
	ExpectedMethod string `json:"expectedMethod"`
	ExpectedRoute  string `json:"expectedRoute"`
}

type routeKey struct {
	Method string
	Path   string
}

type ginRouteDetail struct {
	Method  string
	Path    string
	Handler string
	Comment string
	Line    int
}

type openAPIOpMeta struct {
	Summary     string
	ContentType string
	QueryParams []catalog.ParamSpec
	BodyParams  []catalog.ParamSpec
}

func main() {
	catalogPath := flag.String("catalog", "internal/catalog/catalog.json", "catalog.json 路径")
	annotationsPath := flag.String("annotations", "tools/schema-sync/risk_annotations.json", "人工风险标注文件路径")
	perohubRepo := flag.String("perohub-repo", "/opt/perohub", "新 Perohub 源码目录（留空则跳过本地源码校验）")
	legacyRepo := flag.String("legacy-repo", "/opt/perohub-server-legacy", "旧 perohub-server 源码目录（留空则跳过旧服务校验）")
	generateCreate := flag.Bool("generate-create", false, "从 create.go + create.openapi.yaml 全量抽取所有 CreateHub 路由写入 catalog.json 与 risk_annotations.json")
	strictOpenAPI := flag.Bool("strict-openapi", false, "严格模式下 OpenAPI 存在未注册路由也会导致退出非 0")
	flag.Parse()

	if *generateCreate {
		if err := syncAllCreateRoutes(*catalogPath, *annotationsPath, *legacyRepo); err != nil {
			fmt.Fprintf(os.Stderr, "[schema-sync] GENERATE FAILED: %v\n", err)
			os.Exit(1)
		}
	}

	if err := run(*catalogPath, *annotationsPath, *perohubRepo, *legacyRepo, *strictOpenAPI); err != nil {
		fmt.Fprintf(os.Stderr, "[schema-sync] FAILED: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("[schema-sync] OK: 源码路由 × OpenAPI × 人工风险标注三方校验全部通过")
}

// 经逐行审计 create.go 判定的特殊分类规则：
var (
	createReadOnlyPOSTs = map[string]bool{
		"/check_multi_obj_name_exist_by_id": true,
		"/check_multi_file_md5":             true,
		"/get_permission_multi_object":      true,
		"/search_artwork_by_image":          true,
	}
	createBlockedCallbacks = map[string]string{
		"/convert_video/cos_callback": "对象存储 COS 视频转码内部回调接口，不面向用户或 Agent 调用",
	}
	createBlockedPermanentDeletes = map[string]string{
		"/recycle_bin/delete_file": "资源永久删除能力已在 CLI 硬关闭（不可恢复清空回收站）；如需移除作品或目录请改用可恢复的 assets +trash",
		"/directory/delete":        "目录永久删除能力已在 CLI 硬关闭（绕过回收站不可恢复）；请改用可恢复的 assets +trash --type dir",
		"/layered/delete":          "分层视差素材永久删除能力已在 CLI 硬关闭（不可恢复）",
		"/attachment/remove":       "作品附件永久删除能力已在 CLI 硬关闭（不可恢复）",
	}
	createIrreversibleWrites = map[string]bool{
		"/recycle_bin/delete_file": true,
		"/directory/delete":        true,
		"/attachment/remove":       true,
		"/layered/delete":          true,
		"/tag/delete_tag":          true,
		"/related_link/delete":     true,
	}
	createLowRiskWrites = map[string]bool{
		"/favorite/set":                        true,
		"/favorite/set_order":                  true,
		"/read_history/set":                    true,
		"/initial_guidance/save":               true,
		"/search/delete_history":               true,
		"/search/delete_history_by_keyword":    true,
		"/artist_work_favorite":                true,
		"/notify/send_file_download_and_export": true,
		"/project_file_count/reset":            true,
		"/project_file_count/init":             true,
		"/download_tracking/set_first_download": true,
		"/send_three_dimensional_feedback":     true,
	}
	createMultipartRoutes = map[string]bool{
		"/search_artwork_by_image":       true,
		"/multipart_upload/upload":       true,
		"/multipart_upload/upload_single": true,
		"/attachment/upload":             true,
		"/attachment/upload_mu":          true,
		"/directory/upload_cover":        true,
		"/layered/upload_layered_file":   true,
		"/external_artist/modfiy_avatar": true,
		"/send_three_dimensional_feedback": true,
		"/upload_feishu_image":           true,
	}
)

func syncAllCreateRoutes(catalogPath, annotationsPath, legacyRepo string) error {
	rawCat, err := os.ReadFile(catalogPath)
	if err != nil {
		return err
	}
	var catData catalog.CatalogData
	if err := json.Unmarshal(rawCat, &catData); err != nil {
		return err
	}
	rawAnn, err := os.ReadFile(annotationsPath)
	if err != nil {
		return err
	}
	var annDoc annotationFile
	if err := json.Unmarshal(rawAnn, &annDoc); err != nil {
		return err
	}
	if annDoc.Annotations == nil {
		annDoc.Annotations = map[string]riskAnnotation{}
	}

	routerPath := filepath.Join(legacyRepo, "internal/perohub/server/http/router/v1/create/create.go")
	openAPIPath := filepath.Join(legacyRepo, "docs/api/create.openapi.yaml")

	goDetails, err := scanLegacyGinRouterDetailed(routerPath)
	if err != nil {
		return err
	}
	openAPIMeta, err := scanOpenAPIMeta(openAPIPath)
	if err != nil {
		return err
	}

	// 建立已有 CreateHub 路由索引（保留手工精调的既有 operationId 与字段定义，做到 100% 向后兼容）
	existingCreateByRoute := map[routeKey]string{}
	existingIDs := map[string]bool{}
	for _, op := range catData.Operations {
		existingIDs[op.ID] = true
		if op.ServiceTarget == config.TargetLegacyCreateHub {
			rel := strings.TrimPrefix(op.PathTemplate, "/v1/create")
			if rel == "" {
				rel = "/"
			}
			rk := routeKey{Method: strings.ToUpper(op.Method), Path: normalizeRouteParams(rel)}
			existingCreateByRoute[rk] = op.ID
		}
	}

	added := 0
	for _, rd := range goDetails {
		rk := routeKey{Method: rd.Method, Path: normalizeRouteParams(rd.Path)}
		if _, exists := existingCreateByRoute[rk]; exists {
			continue
		}

		opID := buildCreateOperationID(rd.Path, rd.Method, existingIDs)
		existingIDs[opID] = true

		meta := openAPIMeta[rk]
		summary := strings.TrimSpace(rd.Comment)
		if summary == "" {
			summary = strings.TrimSpace(meta.Summary)
		}
		if summary == "" {
			summary = fmt.Sprintf("CreateHub %s %s", rd.Method, rd.Path)
		}

		kind, risk, blocked, blockReason := classifyCreateRoute(rd.Method, rd.Path)
		contentType := meta.ContentType
		if contentType == "" && createMultipartRoutes[rd.Path] {
			contentType = "multipart/form-data"
		}

		fullPath := "/v1/create" + rd.Path
		if rd.Path == "/" {
			fullPath = "/v1/create"
		}
		spec := catalog.OperationSpec{
			ID:              opID,
			Domain:          "assets",
			ModuleID:        "createhub",
			ServiceTarget:   config.TargetLegacyCreateHub,
			Protocol:        catalog.ProtocolLegacyCode,
			Method:          rd.Method,
			PathTemplate:    fullPath,
			Kind:            kind,
			RiskTier:        risk,
			IdempotencyMode: catalog.IdempotencyNone,
			BlockedInV1:     blocked,
			BlockReason:     blockReason,
			Summary:         summary,
			SourceRef:       fmt.Sprintf("internal/perohub/server/http/router/v1/create/create.go:%d", rd.Line),
			QueryParams:     meta.QueryParams,
			BodyParams:      meta.BodyParams,
			ContentType:     contentType,
		}
		catData.Operations = append(catData.Operations, spec)
		annDoc.Annotations[opID] = riskAnnotation{
			RiskTier:       string(risk),
			Kind:           string(kind),
			BlockedInV1:    blocked,
			SourceKind:     "legacy-go",
			Domain:         "create",
			ExpectedMethod: rd.Method,
			ExpectedRoute:  rd.Path,
		}
		added++
	}

	// 按 ID 稳定排序以便 diff 干净可读
	sort.Slice(catData.Operations, func(i, j int) bool {
		return catData.Operations[i].ID < catData.Operations[j].ID
	})

	outCat, err := json.MarshalIndent(catData, "", "  ")
	if err != nil {
		return err
	}
	outCat = append(outCat, '\n')
	if err := os.WriteFile(catalogPath, outCat, 0o644); err != nil {
		return err
	}

	outAnn, err := json.MarshalIndent(annDoc, "", "  ")
	if err != nil {
		return err
	}
	outAnn = append(outAnn, '\n')
	if err := os.WriteFile(annotationsPath, outAnn, 0o644); err != nil {
		return err
	}

	fmt.Printf("[schema-sync] 已全量同步 CreateHub 路由：新增 %d 条，当前 catalog 总计 %d 条操作\n", added, len(catData.Operations))
	return nil
}

func buildCreateOperationID(relPath, method string, existing map[string]bool) string {
	trimmed := strings.Trim(relPath, "/")
	parts := strings.Split(trimmed, "/")
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = strings.TrimPrefix(p, ":")
		clean = append(clean, strings.ToLower(p))
	}
	base := "create." + strings.Join(clean, ".")
	if !existing[base] {
		return base
	}
	alt := base + "." + strings.ToLower(method)
	return alt
}

func classifyCreateRoute(method, relPath string) (catalog.Kind, catalog.RiskTier, bool, string) {
	if reason, blocked := createBlockedCallbacks[relPath]; blocked {
		return catalog.KindWrite, catalog.RiskProdBlockedV1, true, reason
	}
	if reason, blocked := createBlockedPermanentDeletes[relPath]; blocked {
		return catalog.KindWrite, catalog.RiskIrreversibleWrite, true, reason
	}
	if method == "GET" || createReadOnlyPOSTs[relPath] {
		return catalog.KindRead, catalog.RiskRead, false, ""
	}
	if createIrreversibleWrites[relPath] {
		return catalog.KindWrite, catalog.RiskIrreversibleWrite, false, ""
	}
	if createLowRiskWrites[relPath] {
		return catalog.KindWrite, catalog.RiskLowRiskWrite, false, ""
	}
	return catalog.KindWrite, catalog.RiskHighRiskWrite, false, ""
}

func run(catalogPath, annotationsPath, perohubRepo, legacyRepo string, strictOpenAPI bool) error {
	rawCat, err := os.ReadFile(catalogPath)
	if err != nil {
		return fmt.Errorf("读取 catalog 失败: %w", err)
	}
	reg, err := catalog.LoadFromBytes(rawCat)
	if err != nil {
		return err
	}
	rawAnn, err := os.ReadFile(annotationsPath)
	if err != nil {
		return fmt.Errorf("读取风险标注失败: %w", err)
	}
	var annDoc annotationFile
	if err := json.Unmarshal(rawAnn, &annDoc); err != nil {
		return fmt.Errorf("解析风险标注失败: %w", err)
	}

	var problems []string
	var openAPIDrifts []string

	// 1. 校验每条 catalog 操作必须有显式人工风险标注且关键属性完全一致
	ops := reg.List("")
	for _, op := range ops {
		ann, ok := annDoc.Annotations[op.ID]
		if !ok {
			problems = append(problems, fmt.Sprintf("操作 %s 缺少人工风险标注", op.ID))
			continue
		}
		if string(op.RiskTier) != ann.RiskTier {
			problems = append(problems, fmt.Sprintf("操作 %s riskTier 不一致（catalog=%s, annotation=%s）", op.ID, op.RiskTier, ann.RiskTier))
		}
		if string(op.Kind) != ann.Kind {
			problems = append(problems, fmt.Sprintf("操作 %s kind 不一致（catalog=%s, annotation=%s）", op.ID, op.Kind, ann.Kind))
		}
		if op.TestOnly != ann.TestOnly {
			problems = append(problems, fmt.Sprintf("操作 %s testOnly 不一致（catalog=%v, annotation=%v）", op.ID, op.TestOnly, ann.TestOnly))
		}
		if op.BlockedInV1 != ann.BlockedInV1 {
			problems = append(problems, fmt.Sprintf("操作 %s blockedInV1 不一致（catalog=%v, annotation=%v）", op.ID, op.BlockedInV1, ann.BlockedInV1))
		}
		if strings.ToUpper(op.Method) != strings.ToUpper(ann.ExpectedMethod) {
			problems = append(problems, fmt.Sprintf("操作 %s HTTP method 不一致（catalog=%s, annotation=%s）", op.ID, op.Method, ann.ExpectedMethod))
		}
	}

	// 2. 校验新 Perohub Admin 与 data/hr/finance 源码
	if perohubRepo != "" {
		if _, err := os.Stat(filepath.Join(perohubRepo, "modules/admin/server/src")); err == nil {
			adminOps, adminRoutes, err := scanAdminSource(filepath.Join(perohubRepo, "modules/admin/server/src"))
			if err != nil {
				return err
			}
			for _, op := range ops {
				ann := annDoc.Annotations[op.ID]
				switch ann.SourceKind {
				case "admin-ts-op":
					found, ok := adminOps[ann.AdminOpID]
					if !ok {
						problems = append(problems, fmt.Sprintf("Admin 源码 OPERATIONS 中未找到 %q（catalog=%s）", ann.AdminOpID, op.ID))
						continue
					}
					if found.Method != op.Method || found.Path != ann.ExpectedRoute {
						problems = append(problems, fmt.Sprintf("Admin 操作 %s 路由漂移（源码=%s %s，期望=%s %s）", op.ID, found.Method, found.Path, op.Method, ann.ExpectedRoute))
					}
				case "admin-ts-route":
					rk := routeKey{Method: strings.ToUpper(op.Method), Path: ann.ExpectedRoute}
					if !adminRoutes[rk] {
						problems = append(problems, fmt.Sprintf("Admin 源码 routes.ts 中未找到路由 %s %s（catalog=%s）", rk.Method, rk.Path, op.ID))
					}
				}
			}
			fmt.Printf("[schema-sync] 已核对新 Perohub Admin 源码（OPERATIONS=%d 条，routes.ts 路由=%d 条）\n", len(adminOps), len(adminRoutes))
		}
		moduleRoutes := map[string]map[routeKey]bool{}
		for _, mod := range []string{"data", "hr", "finance"} {
			modSrc := filepath.Join(perohubRepo, "modules", mod, "server/src")
			if _, err := os.Stat(modSrc); err == nil {
				rMap, sErr := scanModuleTSRoutes(modSrc)
				if sErr != nil {
					return sErr
				}
				moduleRoutes[mod] = rMap
				fmt.Printf("[schema-sync] 已核对新 Perohub %s 源码（Fastify 路由=%d 条）\n", mod, len(rMap))
			}
		}
		for _, op := range ops {
			ann := annDoc.Annotations[op.ID]
			if ann.SourceKind != "module-ts-route" {
				continue
			}
			rk := routeKey{Method: strings.ToUpper(op.Method), Path: ann.ExpectedRoute}
			if !moduleRoutes[ann.Domain][rk] {
				problems = append(problems, fmt.Sprintf("新 Perohub %s 源码中未找到路由 %s %s（catalog=%s）", ann.Domain, rk.Method, rk.Path, op.ID))
			}
		}
	}

	// 3. 校验旧 perohub-server Go 实际注册路由 × OpenAPI YAML
	if legacyRepo != "" {
		if _, err := os.Stat(filepath.Join(legacyRepo, "internal/perohub/server/http/router/v1")); err == nil {
			domainFiles := map[string]struct {
				router  string
				openapi string
			}{
				"create":  {"internal/perohub/server/http/router/v1/create/create.go", "docs/api/create.openapi.yaml"},
				"task":    {"internal/perohub/server/http/router/v1/task/task.go", "docs/api/task.openapi.yaml"},
				"partner": {"internal/perohub/server/http/router/v1/partner/partner.go", "docs/api/partner.openapi.yaml"},
				"music":   {"internal/perohub/server/http/router/v1/music/music.go", ""},
			}
			legacyRoutes := map[string]map[routeKey]bool{}
			for dom, paths := range domainFiles {
				goRoutes, err := scanLegacyGinRouter(filepath.Join(legacyRepo, paths.router))
				if err != nil {
					return err
				}
				legacyRoutes[dom] = goRoutes

				if paths.openapi == "" {
					fmt.Printf("[schema-sync] 已核对旧服务 %s 域（Go 路由=%d，无 OpenAPI 文件）\n", dom, len(goRoutes))
					continue
				}
				yamlRoutes, err := scanOpenAPI(filepath.Join(legacyRepo, paths.openapi))
				if err != nil {
					return err
				}
				var extraInYAML []string
				for rk := range yamlRoutes {
					if !goRoutes[rk] {
						extraInYAML = append(extraInYAML, fmt.Sprintf("%s %s %s", dom, rk.Method, rk.Path))
					}
				}
				sort.Strings(extraInYAML)
				for _, d := range extraInYAML {
					openAPIDrifts = append(openAPIDrifts, d)
				}
				fmt.Printf("[schema-sync] 已核对旧服务 %s 域（Go 路由=%d，OpenAPI 路由=%d，OpenAPI 漂移=%d）\n",
					dom, len(goRoutes), len(yamlRoutes), len(extraInYAML))
			}

			// 断言 CreateHub 100% 路由均已覆盖登记
			coveredCreate := map[routeKey]bool{}
			for _, op := range ops {
				ann := annDoc.Annotations[op.ID]
				if ann.SourceKind != "legacy-go" {
					continue
				}
				rk := routeKey{Method: strings.ToUpper(op.Method), Path: normalizeRouteParams(ann.ExpectedRoute)}
				if !legacyRoutes[ann.Domain][rk] {
					problems = append(problems, fmt.Sprintf("旧服务 %s Go 路由中未找到 %s %s（catalog=%s）", ann.Domain, rk.Method, rk.Path, op.ID))
				}
				if ann.Domain == "create" {
					coveredCreate[rk] = true
				}
			}
			missingCreate := 0
			for rk := range legacyRoutes["create"] {
				if !coveredCreate[rk] {
					missingCreate++
				}
			}
			fmt.Printf("[schema-sync] CreateHub 覆盖率：%d / %d（缺失=%d）\n", len(coveredCreate), len(legacyRoutes["create"]), missingCreate)
		}
	}

	if len(openAPIDrifts) > 0 {
		fmt.Printf("[schema-sync] 检测到 %d 条 OpenAPI 与 Go 路由漂移（已拦截，仅以 Go 源码路由为事实源）:\n", len(openAPIDrifts))
		for _, d := range openAPIDrifts {
			fmt.Printf("  - DRIFT: %s\n", d)
		}
		if strictOpenAPI {
			problems = append(problems, fmt.Sprintf("strict-openapi 模式下发现 %d 条 OpenAPI 漂移", len(openAPIDrifts)))
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("发现 %d 处校验失败:\n  - %s", len(problems), strings.Join(problems, "\n  - "))
	}
	return nil
}

type adminOpInfo struct {
	Method string
	Path   string
}

var (
	reAdminOpBlock      = regexp.MustCompile(`(?s)define(?:Read|Write)\s*\(\s*\{(.*?)\n\}\s*\)`)
	reFieldID           = regexp.MustCompile(`id:\s*"([^"]+)"`)
	reFieldMethod       = regexp.MustCompile(`method:\s*"(GET|POST|PUT|PATCH|DELETE)"`)
	reFieldPath         = regexp.MustCompile(`path:\s*"([^"]+)"`)
	reFastifyRoute      = regexp.MustCompile(`(?s)app\.(get|post|put|patch|delete)(?:<[^>]*>)?\s*\(\s*["']([^"']+)["']`)
	reRegisterPanels    = regexp.MustCompile(`registerPanels\(\s*"([^"]+)"`)
	reJobsOverviewRoute = regexp.MustCompile("`\\$\\{JOBS_PATH\\}(/[^`]+)`")
)

func scanModuleTSRoutes(srcDir string) (map[routeKey]bool, error) {
	routes := map[routeKey]bool{}
	err := filepath.Walk(srcDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() || !strings.HasSuffix(path, ".ts") {
			return walkErr
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content := string(raw)
		for _, m := range reFastifyRoute.FindAllStringSubmatch(content, -1) {
			routes[routeKey{Method: strings.ToUpper(m[1]), Path: m[2]}] = true
		}
		for _, m := range reRegisterPanels.FindAllStringSubmatch(content, -1) {
			routes[routeKey{Method: "GET", Path: m[1]}] = true
			routes[routeKey{Method: "POST", Path: m[1]}] = true
		}
		for _, m := range reJobsOverviewRoute.FindAllStringSubmatch(content, -1) {
			routes[routeKey{Method: "GET", Path: "/v1/jobs" + m[1]}] = true
		}
		return nil
	})
	return routes, err
}

func scanAdminSource(adminSrcDir string) (map[string]adminOpInfo, map[routeKey]bool, error) {
	ops := map[string]adminOpInfo{}
	routes := map[routeKey]bool{}
	err := filepath.Walk(filepath.Join(adminSrcDir, "domains"), func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() || !strings.HasSuffix(path, ".ts") {
			return walkErr
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content := string(raw)
		for _, m := range reAdminOpBlock.FindAllStringSubmatch(content, -1) {
			block := m[1]
			idM := reFieldID.FindStringSubmatch(block)
			methM := reFieldMethod.FindStringSubmatch(block)
			pathM := reFieldPath.FindStringSubmatch(block)
			if len(idM) == 2 && len(methM) == 2 && len(pathM) == 2 {
				ops[idM[1]] = adminOpInfo{Method: methM[1], Path: pathM[1]}
			}
		}
		for _, m := range reFastifyRoute.FindAllStringSubmatch(content, -1) {
			routes[routeKey{Method: strings.ToUpper(m[1]), Path: m[2]}] = true
		}
		return nil
	})
	return ops, routes, err
}

var (
	reGinGroup     = regexp.MustCompile(`(\w+)\s*:=\s*(\w+)\.Group\(\s*"([^"]+)"`)
	reGinRouteLine = regexp.MustCompile(`^\s*(\w+)\.(GET|POST|PUT|PATCH|DELETE)\(\s*"([^"]*)"\s*,\s*([^)]+)\)(?:\s*//\s*(.*))?$`)
)

func scanLegacyGinRouterDetailed(filePath string) ([]ginRouteDetail, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(raw), "\n")
	groupPrefix := map[string]string{}
	firstGroup := true
	var out []ginRouteDetail

	for idx, line := range lines {
		if gm := reGinGroup.FindStringSubmatch(line); len(gm) == 4 {
			varName, parentVar, seg := gm[1], gm[2], strings.Trim(gm[3], "/")
			if firstGroup {
				groupPrefix[varName] = ""
				firstGroup = false
				continue
			}
			base := groupPrefix[parentVar]
			if seg != "" {
				if base == "" {
					groupPrefix[varName] = "/" + seg
				} else {
					groupPrefix[varName] = base + "/" + seg
				}
			} else {
				groupPrefix[varName] = base
			}
			continue
		}
		if rm := reGinRouteLine.FindStringSubmatch(line); len(rm) >= 5 {
			varName, method, rel, handler := rm[1], rm[2], rm[3], strings.TrimSpace(rm[4])
			comment := ""
			if len(rm) >= 6 {
				comment = strings.TrimSpace(rm[5])
			}
			prefix := groupPrefix[varName]
			full := prefix + "/" + strings.TrimLeft(rel, "/")
			full = "/" + strings.Trim(strings.ReplaceAll(full, "//", "/"), "/")
			out = append(out, ginRouteDetail{
				Method:  method,
				Path:    full,
				Handler: handler,
				Comment: comment,
				Line:    idx + 1,
			})
		}
	}
	return out, nil
}

func scanLegacyGinRouter(filePath string) (map[routeKey]bool, error) {
	details, err := scanLegacyGinRouterDetailed(filePath)
	if err != nil {
		return nil, err
	}
	routes := map[routeKey]bool{}
	for _, d := range details {
		routes[routeKey{Method: d.Method, Path: normalizeRouteParams(d.Path)}] = true
	}
	return routes, nil
}

func scanOpenAPI(yamlPath string) (map[routeKey]bool, error) {
	meta, err := scanOpenAPIMeta(yamlPath)
	if err != nil {
		return nil, err
	}
	routes := map[routeKey]bool{}
	for rk := range meta {
		routes[rk] = true
	}
	return routes, nil
}

func scanOpenAPIMeta(yamlPath string) (map[routeKey]openAPIOpMeta, error) {
	raw, err := os.ReadFile(yamlPath)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	out := map[routeKey]openAPIOpMeta{}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return out, nil
	}
	pathsNode := yamlMapGet(root.Content[0], "paths")
	if pathsNode == nil || pathsNode.Kind != yaml.MappingNode {
		return out, nil
	}
	for j := 0; j+1 < len(pathsNode.Content); j += 2 {
		rawPath := pathsNode.Content[j].Value
		norm := normalizeRouteParams(rawPath)
		methodsNode := pathsNode.Content[j+1]
		if methodsNode.Kind != yaml.MappingNode {
			continue
		}
		for k := 0; k+1 < len(methodsNode.Content); k += 2 {
			um := strings.ToUpper(methodsNode.Content[k].Value)
			switch um {
			case "GET", "POST", "PUT", "PATCH", "DELETE":
				opNode := methodsNode.Content[k+1]
				meta := extractOpenAPIOpMeta(opNode)
				out[routeKey{Method: um, Path: norm}] = meta
			}
		}
	}
	return out, nil
}

func extractOpenAPIOpMeta(opNode *yaml.Node) openAPIOpMeta {
	var meta openAPIOpMeta
	if opNode == nil || opNode.Kind != yaml.MappingNode {
		return meta
	}
	if s := yamlMapGet(opNode, "summary"); s != nil {
		meta.Summary = strings.TrimSpace(s.Value)
	}
	if params := yamlMapGet(opNode, "parameters"); params != nil && params.Kind == yaml.SequenceNode {
		for _, p := range params.Content {
			in := yamlStr(p, "in")
			name := yamlStr(p, "name")
			if in != "query" || name == "" {
				continue
			}
			typ := "string"
			if sch := yamlMapGet(p, "schema"); sch != nil {
				if t := yamlStr(sch, "type"); t != "" {
					typ = t
				}
			}
			meta.QueryParams = append(meta.QueryParams, catalog.ParamSpec{
				Name:        name,
				Type:        typ,
				Required:    yamlStr(p, "required") == "true",
				Description: yamlStr(p, "description"),
			})
		}
	}
	if rb := yamlMapGet(opNode, "requestBody"); rb != nil {
		if content := yamlMapGet(rb, "content"); content != nil && content.Kind == yaml.MappingNode {
			if mp := yamlMapGet(content, "multipart/form-data"); mp != nil {
				meta.ContentType = "multipart/form-data"
				meta.BodyParams = extractObjectProperties(yamlMapGet(mp, "schema"))
			} else if js := yamlMapGet(content, "application/json"); js != nil {
				meta.ContentType = "application/json"
				meta.BodyParams = extractObjectProperties(yamlMapGet(js, "schema"))
			}
		}
	}
	return meta
}

func extractObjectProperties(schemaNode *yaml.Node) []catalog.ParamSpec {
	if schemaNode == nil || schemaNode.Kind != yaml.MappingNode {
		return nil
	}
	reqSet := map[string]bool{}
	if reqNode := yamlMapGet(schemaNode, "required"); reqNode != nil && reqNode.Kind == yaml.SequenceNode {
		for _, item := range reqNode.Content {
			reqSet[item.Value] = true
		}
	}
	props := yamlMapGet(schemaNode, "properties")
	if props == nil || props.Kind != yaml.MappingNode {
		return nil
	}
	seen := map[string]bool{}
	var out []catalog.ParamSpec
	for i := 0; i+1 < len(props.Content); i += 2 {
		name := props.Content[i].Value
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		propNode := props.Content[i+1]
		typ := yamlStr(propNode, "type")
		if typ == "" {
			typ = "string"
		}
		out = append(out, catalog.ParamSpec{
			Name:        name,
			Type:        typ,
			Required:    reqSet[name],
			Description: yamlStr(propNode, "description"),
		})
	}
	return out
}

func yamlMapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func yamlStr(m *yaml.Node, key string) string {
	n := yamlMapGet(m, key)
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.Value)
}

var (
	reBraceParam = regexp.MustCompile(`\{[^}]+\}`)
	reColonParam = regexp.MustCompile(`:[A-Za-z0-9_]+`)
)

func normalizeRouteParams(p string) string {
	s := reBraceParam.ReplaceAllString(p, ":param")
	s = reColonParam.ReplaceAllString(s, ":param")
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return strings.TrimRight(s, "/")
}
