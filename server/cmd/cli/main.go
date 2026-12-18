// Package main 提供 fndeckctl 命令行工具，支持登录、节点/应用查询、本地代码一键部署、日志查看以及 MCP Stdio 桥接。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type cliConfig struct {
	HubURL    string `json:"hub_url"`
	Token     string `json:"token"`
	Workspace string `json:"workspace"`
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "login":
		err = cmdLogin(args)
	case "node":
		err = cmdNode(args)
	case "app":
		err = cmdApp(args)
	case "deploy":
		err = cmdDeploy(args)
	case "logs":
		err = cmdLogs(args)
	case "mcp":
		err = cmdMCP(args)
	default:
		printUsage()
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`fndeckctl - fndeck 命令行工具

用法：
  fndeckctl login  -hub https://fn.example.com -account <user> -password <pass> [-workspace <ws>]
  fndeckctl node   list
  fndeckctl app    list [-workspace <ws>]
  fndeckctl deploy -app <slug> -dir <代码目录> [-workspace <ws>] [-deps <依赖文件>] [-note <说明>]
  fndeckctl logs   -app <slug> [-workspace <ws>] [-lines 100] [-type runtime|build]
  fndeckctl mcp    stdio [-hub <url>] [-token <fnd_xxx>]`)
}

func configPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".fndeck", "config.json")
}

func loadConfig() cliConfig {
	var cfg cliConfig
	if raw, err := os.ReadFile(configPath()); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	if v := strings.TrimSpace(os.Getenv("FNDECK_HUB_URL")); v != "" {
		cfg.HubURL = v
	}
	if v := strings.TrimSpace(os.Getenv("FNDECK_TOKEN")); v != "" {
		cfg.Token = v
	}
	if v := strings.TrimSpace(os.Getenv("FNDECK_WORKSPACE")); v != "" {
		cfg.Workspace = v
	}
	return cfg
}

func saveConfig(cfg cliConfig) error {
	p := configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(p, b, 0o600)
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	var (
		hubURL   string
		account  string
		password string
		ws       string
	)
	fs.StringVar(&hubURL, "hub", "http://127.0.0.1:8000", "Hub 地址")
	fs.StringVar(&account, "account", "", "用户名或邮箱")
	fs.StringVar(&password, "password", "", "密码")
	fs.StringVar(&ws, "workspace", "", "默认工作空间 slug")
	_ = fs.Parse(args)

	hubURL = strings.TrimRight(hubURL, "/")
	raw, err := apiCall(hubURL, "", http.MethodPost, "/api/v1/auth/login", map[string]string{
		"account":  account,
		"password": password,
	})
	if err != nil {
		return err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			AccessToken string `json:"access_token"`
			User        struct {
				Username string `json:"username"`
			} `json:"user"`
		} `json:"data"`
	}
	if err = json.Unmarshal(raw, &resp); err != nil || resp.Code != 0 {
		return fmt.Errorf("登录失败：%s", string(raw))
	}
	if ws == "" {
		ws = resp.Data.User.Username
	}
	if err = saveConfig(cliConfig{HubURL: hubURL, Token: resp.Data.AccessToken, Workspace: ws}); err != nil {
		return err
	}
	fmt.Printf("登录成功：用户=%s，默认空间=%s\n", resp.Data.User.Username, ws)
	return nil
}

func cmdNode(args []string) error {
	cfg := loadConfig()
	raw, err := apiCall(cfg.HubURL, cfg.Token, http.MethodGet, "/api/v1/nodes?workspace="+cfg.Workspace, nil)
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func cmdApp(args []string) error {
	cfg := loadConfig()
	fs := flag.NewFlagSet("app", flag.ExitOnError)
	var ws string
	fs.StringVar(&ws, "workspace", cfg.Workspace, "工作空间 slug")
	if len(args) > 0 && args[0] == "list" {
		_ = fs.Parse(args[1:])
	} else {
		_ = fs.Parse(args)
	}
	raw, err := apiCall(cfg.HubURL, cfg.Token, http.MethodGet, "/api/v1/workspaces/"+ws+"/apps", nil)
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func cmdDeploy(args []string) error {
	cfg := loadConfig()
	fs := flag.NewFlagSet("deploy", flag.ExitOnError)
	var (
		ws       string
		appSlug  string
		dir      string
		depsFile string
		entry    string
		note     string
	)
	fs.StringVar(&ws, "workspace", cfg.Workspace, "工作空间 slug")
	fs.StringVar(&appSlug, "app", "", "目标应用 slug")
	fs.StringVar(&dir, "dir", ".", "本地源码目录")
	fs.StringVar(&depsFile, "deps", "", "可选依赖清单文件路径")
	fs.StringVar(&entry, "entry", "", "可选入口文件路径")
	fs.StringVar(&note, "note", "", "发布说明")
	_ = fs.Parse(args)

	if appSlug == "" {
		return fmt.Errorf("必须指定 -app 参数")
	}

	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			if d != nil && d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			return walkErr
		}
		rel, _ := filepath.Rel(dir, path)
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		files[filepath.ToSlash(rel)] = string(content)
		return nil
	})
	if err != nil {
		return err
	}

	depsText := ""
	if depsFile != "" {
		if b, readErr := os.ReadFile(depsFile); readErr == nil {
			depsText = string(b)
		}
	}

	raw, err := apiCall(cfg.HubURL, cfg.Token, http.MethodPost,
		fmt.Sprintf("/api/v1/workspaces/%s/apps/%s/releases/code", ws, appSlug),
		map[string]any{
			"files":        files,
			"dependencies": depsText,
			"entry":        entry,
			"note":         note,
		})
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func cmdLogs(args []string) error {
	cfg := loadConfig()
	fs := flag.NewFlagSet("logs", flag.ExitOnError)
	var (
		ws      string
		appSlug string
		lines   int
		logType string
	)
	fs.StringVar(&ws, "workspace", cfg.Workspace, "工作空间 slug")
	fs.StringVar(&appSlug, "app", "", "目标应用 slug")
	fs.IntVar(&lines, "lines", 100, "返回行数")
	fs.StringVar(&logType, "type", "runtime", "日志类型：runtime 或 build")
	_ = fs.Parse(args)

	path := fmt.Sprintf("/api/v1/workspaces/%s/apps/%s/logs?lines=%d&type=%s", ws, appSlug, lines, logType)
	raw, err := apiCall(cfg.HubURL, cfg.Token, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

// cmdMCP 提供标准 MCP Stdio 到 Hub Streamable HTTP(/mcp) 的零配置桥接。
func cmdMCP(args []string) error {
	if len(args) == 0 || args[0] != "stdio" {
		return fmt.Errorf("用法：fndeckctl mcp stdio [-hub <url>] [-token <fnd_xxx>]")
	}
	cfg := loadConfig()
	fs := flag.NewFlagSet("mcp stdio", flag.ExitOnError)
	fs.StringVar(&cfg.HubURL, "hub", cfg.HubURL, "Hub 地址")
	fs.StringVar(&cfg.Token, "token", cfg.Token, "PAT 或 JWT 令牌")
	_ = fs.Parse(args[1:])

	if cfg.HubURL == "" || cfg.Token == "" {
		return fmt.Errorf("请先配置 hub 地址和访问令牌（参数或环境变量 FNDECK_HUB_URL / FNDECK_TOKEN）")
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		respBytes, err := postRawJSON(strings.TrimRight(cfg.HubURL, "/")+"/mcp", cfg.Token, []byte(line))
		if err != nil {
			errObj, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"error":   map[string]any{"code": -32000, "message": err.Error()},
			})
			fmt.Println(string(errObj))
			continue
		}
		trimmed := strings.TrimSpace(string(respBytes))
		if trimmed != "" {
			fmt.Println(trimmed)
		}
	}
	return scanner.Err()
}

func apiCall(hubURL, token, method, path string, body any) ([]byte, error) {
	if hubURL == "" {
		return nil, fmt.Errorf("未配置 Hub 地址，请先执行 fndeckctl login")
	}
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, strings.TrimRight(hubURL, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func postRawJSON(fullURL, token string, raw []byte) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, fullURL, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
