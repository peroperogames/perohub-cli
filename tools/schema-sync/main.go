// schema-sync 执行“源码实际注册路由 × OpenAPI YAML × 人工风险标注”三方对账，
// 防止因 OpenAPI 漂移（例如 task.openapi.yaml 错挂路由或遗漏接口）或遗漏风险定级导致危险命令进入发布产物。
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
)

type annotationFile struct {
	SchemaVersion int                       `json:"schemaVersion"`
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

func main() {
	catalogPath := flag.String("catalog", "internal/catalog/catalog.json", "catalog.json 路径")
	annotationsPath := flag.String("annotations", "tools/schema-sync/risk_annotations.json", "人工风险标注文件路径")
	perohubRepo := flag.String("perohub-repo", "/opt/perohub", "新 Perohub 源码目录（留空则跳过本地源码校验）")
	legacyRepo := flag.String("legacy-repo", "/opt/perohub-server-legacy", "旧 perohub-server 源码目录（留空则跳过旧服务校验）")
	strictOpenAPI := flag.Bool("strict-openapi", false, "严格模式下 OpenAPI 存在未注册路由也会导致退出非 0")
	flag.Parse()

	if err := run(*catalogPath, *annotationsPath, *perohubRepo, *legacyRepo, *strictOpenAPI); err != nil {
		fmt.Fprintf(os.Stderr, "[schema-sync] FAILED: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("[schema-sync] OK: 源码路由 × OpenAPI × 人工风险标注三方校验全部通过")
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

	// 2. 校验新 Perohub Admin 源码（同时扫描 OPERATIONS 与 */routes.ts）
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
		// 核对 data / hr / finance 仓内模块 Fastify 路由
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
				// 检测 OpenAPI 中声明但 Go 实际路由不存在的漂移项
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

			for _, op := range ops {
				ann := annDoc.Annotations[op.ID]
				if ann.SourceKind != "legacy-go" {
					continue
				}
				rk := routeKey{Method: strings.ToUpper(op.Method), Path: normalizeRouteParams(ann.ExpectedRoute)}
				if !legacyRoutes[ann.Domain][rk] {
					problems = append(problems, fmt.Sprintf("旧服务 %s Go 路由中未找到 %s %s（catalog=%s）", ann.Domain, rk.Method, rk.Path, op.ID))
				}
			}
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
	reGinGroup = regexp.MustCompile(`(\w+)\s*:=\s*(\w+)\.Group\(\s*"([^"]+)"`)
	reGinRoute = regexp.MustCompile(`(\w+)\.(GET|POST|PUT|PATCH|DELETE)\(\s*"([^"]*)"`)
)

func scanLegacyGinRouter(filePath string) (map[routeKey]bool, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	content := string(raw)
	// 解析 Gin 嵌套 Group 前缀（跳过根域 group，如 create/task/partner）
	groupPrefix := map[string]string{}
	firstGroup := true
	for _, m := range reGinGroup.FindAllStringSubmatch(content, -1) {
		varName, parentVar, seg := m[1], m[2], strings.Trim(m[3], "/")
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
	}
	routes := map[routeKey]bool{}
	for _, m := range reGinRoute.FindAllStringSubmatch(content, -1) {
		varName, method, rel := m[1], m[2], m[3]
		prefix := groupPrefix[varName]
		full := prefix + "/" + strings.TrimLeft(rel, "/")
		full = "/" + strings.Trim(strings.ReplaceAll(full, "//", "/"), "/")
		routes[routeKey{Method: method, Path: normalizeRouteParams(full)}] = true
	}
	return routes, nil
}

func scanOpenAPI(yamlPath string) (map[routeKey]bool, error) {
	raw, err := os.ReadFile(yamlPath)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	routes := map[routeKey]bool{}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return routes, nil
	}
	docMap := root.Content[0]
	for i := 0; i+1 < len(docMap.Content); i += 2 {
		if docMap.Content[i].Value != "paths" {
			continue
		}
		pathsNode := docMap.Content[i+1]
		if pathsNode.Kind != yaml.MappingNode {
			continue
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
					routes[routeKey{Method: um, Path: norm}] = true
				}
			}
		}
	}
	return routes, nil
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
