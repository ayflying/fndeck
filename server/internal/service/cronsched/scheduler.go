package cronsched

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// TriggerResult 表示单次定时任务触发的执行摘要（供手动立即测试与落库使用）。
type TriggerResult struct {
	StatusCode int
	DurationMs int
	Error      string
	BodySample string
}

var (
	startOnce  sync.Once
	localDedup = struct {
		sync.Mutex
		slots map[string]time.Time
	}{slots: make(map[string]time.Time)}
)

// Start 启动全局分布式 Cron 定时任务扫描循环（幂等，单进程仅启动一次）。
func Start(ctx context.Context) {
	startOnce.Do(func() {
		go runLoop(ctx)
	})
}

func runLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	g.Log().Info(ctx, "fndeck 分布式 Cron 定时任务调度器已启动（15s 精度 + Redis 多副本防重）")
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			scanAndDispatch(ctx, now)
		}
	}
}

func scanAndDispatch(ctx context.Context, now time.Time) {
	var crons []*entity.AppCrons
	if err := dao.AppCrons.Ctx(ctx).Where(do.AppCrons{Enabled: true}).Scan(&crons); err != nil {
		return
	}
	for _, c := range crons {
		expr, err := ParseExpr(c.Schedule)
		if err != nil {
			continue
		}
		tzName := strings.TrimSpace(c.Timezone)
		if tzName == "" {
			tzName = "Asia/Shanghai"
		}
		loc, err := time.LoadLocation(tzName)
		if err != nil {
			loc = time.UTC
		}
		nowInTZ := now.In(loc)
		if !expr.Matches(nowInTZ) {
			continue
		}
		slot := nowInTZ.Format("200601021504")
		if !claimSlot(ctx, c.Id, slot) {
			continue
		}
		cronCopy := c
		go func() {
			runCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			TriggerCron(runCtx, cronCopy, false)
		}()
	}
}

// claimSlot 抢占当前分钟槽位的分布式执行锁，确保多副本 Hub 同一分钟仅触发一次。
func claimSlot(ctx context.Context, cronID int64, slot string) bool {
	key := fmt.Sprintf("fnd:cron:lock:%d:%s", cronID, slot)
	if rdb := redisclient.Default(); rdb != nil {
		ok, err := rdb.SetNX(ctx, key, "1", 90*time.Second).Result()
		if err == nil {
			return ok
		}
	}
	// 无 Redis 降级为进程内防重
	localDedup.Lock()
	defer localDedup.Unlock()
	now := time.Now()
	for k, exp := range localDedup.slots {
		if now.After(exp) {
			delete(localDedup.slots, k)
		}
	}
	if _, exists := localDedup.slots[key]; exists {
		return false
	}
	localDedup.slots[key] = now.Add(90 * time.Second)
	return true
}

// TriggerCron 立即通过内部隧道或集群 Peer 触发一次应用定时任务，并将执行结果回写数据库与遥测。
func TriggerCron(ctx context.Context, cronRec *entity.AppCrons, manual bool) TriggerResult {
	started := time.Now()
	res := TriggerResult{}

	if cronRec == nil {
		res.Error = "定时任务记录为空"
		return res
	}

	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: cronRec.AppId}).Scan(&appRec); err != nil || appRec == nil {
		res.Error = "关联应用不存在或已删除"
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		res.Error = "应用所属工作空间不存在"
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}
	if appRec.AssignedNodeId <= 0 {
		res.Error = "应用尚未分配可用执行节点"
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}
	// 应用处于跨池迁移状态时暂停触发定时任务，避免迁移期间产生并发写冲突
	if migrationguard.IsAppMigratingStatus(appRec.Status) {
		res.StatusCode = http.StatusServiceUnavailable
		res.Error = migrationguard.MsgDataFrozen
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}
	// Cron 触发同样受按量计费欠费与每日资源上限约束，防止失控高频定时任务持续刷费
	if reason := billing.DefaultMeter().CheckAllowed(ctx, ws.OwnerUserId, appRec.Id, billing.CheckKindFunction); reason != nil {
		res.StatusCode = reason.HTTPStatus
		res.Error = reason.Message
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}
	var targetNode *entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: appRec.AssignedNodeId}).Scan(&targetNode); err != nil || targetNode == nil {
		res.Error = "目标执行节点不存在"
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}

	method := strings.ToUpper(strings.TrimSpace(cronRec.HttpMethod))
	if method == "" {
		method = http.MethodPost
	}
	targetPath := strings.TrimSpace(cronRec.TargetPath)
	if targetPath == "" {
		targetPath = "/"
	}
	if !strings.HasPrefix(targetPath, "/") {
		targetPath = "/" + targetPath
	}

	var bodyReader io.Reader
	if method != http.MethodGet && strings.TrimSpace(cronRec.PayloadJson) != "" {
		bodyReader = bytes.NewBufferString(cronRec.PayloadJson)
	}

	triggerSource := "schedule"
	if manual {
		triggerSource = "manual"
	}

	var (
		client *http.Client
		reqURL string
		req    *http.Request
		err    error
		hub    = tunnel.DefaultHub()
	)

	switch {
	case strings.TrimSpace(targetNode.DirectIngressUrl) != "":
		reqURL = strings.TrimRight(targetNode.DirectIngressUrl, "/") + targetPath
		req, err = http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
		if err == nil {
			req.Host = appRec.Slug + "-" + ws.Slug + "." + baseDomain()
		}
		client = &http.Client{Timeout: 30 * time.Second}

	case hub.HasLocalSession(targetNode.NodeUid):
		reqURL = "http://" + appRec.Slug + "." + ws.Slug + ".internal" + targetPath
		req, err = http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
		hdr := tunnel.ProxyHeader{
			AppID:         appRec.Id,
			WorkspaceSlug: ws.Slug,
			AppSlug:       appRec.Slug,
		}
		client = &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
					return hub.DialProxy(dialCtx, targetNode.NodeUid, hdr)
				},
				DisableKeepAlives: true,
			},
		}

	default:
		peerURL := hub.FindNodeOwnerPeer(ctx, targetNode.NodeUid)
		if peerURL == "" {
			res.Error = "目标执行节点当前离线"
			res.DurationMs = int(time.Since(started).Milliseconds())
			persistCronResult(ctx, cronRec.Id, res)
			return res
		}
		reqURL = strings.TrimRight(peerURL, "/") + targetPath
		req, err = http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
		if err == nil {
			req.Host = appRec.Slug + "-" + ws.Slug + "." + baseDomain()
			ts, sig := tunnel.SignPeerRequest(method, targetPath, targetNode.NodeUid)
			req.Header.Set(tunnel.HeaderPeerHop, "1")
			req.Header.Set(tunnel.HeaderPeerTs, ts)
			req.Header.Set(tunnel.HeaderPeerSig, sig)
		}
		client = &http.Client{Timeout: 30 * time.Second}
	}

	if err != nil {
		res.Error = "构造定时触发请求失败：" + err.Error()
		res.DurationMs = int(time.Since(started).Milliseconds())
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}

	req.Header.Set("User-Agent", "fndeck-cron/1.0")
	req.Header.Set("X-Fndeck-Workspace", ws.Slug)
	req.Header.Set("X-Fndeck-App", appRec.Slug)
	req.Header.Set("X-Fndeck-Cron-ID", strconv.FormatInt(cronRec.Id, 10))
	req.Header.Set("X-Fndeck-Cron-Name", cronRec.Name)
	req.Header.Set("X-Fndeck-Cron-Trigger", triggerSource)
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, doErr := client.Do(req)
	res.DurationMs = int(time.Since(started).Milliseconds())
	if doErr != nil {
		res.Error = doErr.Error()
		telemetry.Default().RecordGatewayRequest(telemetry.GatewayRequestRecord{
			UserID:      ws.OwnerUserId,
			WorkspaceID: ws.Id,
			AppID:       appRec.Id,
			Workspace:   ws.Slug,
			App:         appRec.Slug,
			Category:    telemetry.CategoryCron,
			Method:      method,
			Path:        targetPath,
			Status:      http.StatusBadGateway,
			LatencyMs:   float64(res.DurationMs),
		})
		persistCronResult(ctx, cronRec.Id, res)
		return res
	}
	defer resp.Body.Close()

	sampleBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	extraBytes, _ := io.Copy(io.Discard, resp.Body)
	respTotalBytes := int64(len(sampleBytes)) + extraBytes
	res.StatusCode = resp.StatusCode
	res.BodySample = string(sampleBytes)
	if resp.StatusCode >= 400 {
		res.Error = fmt.Sprintf("上游返回 HTTP %d", resp.StatusCode)
		alert.DispatchAsync(alert.EventPayload{
			UserID:     ws.OwnerUserId,
			EventType:  alert.EventCronFailed,
			Severity:   alert.SeverityWarning,
			Title:      fmt.Sprintf("定时任务 %s/%s:%s 执行异常（HTTP %d）", ws.Slug, appRec.Slug, cronRec.Name, resp.StatusCode),
			Content:    fmt.Sprintf("触发路径：%s %s，耗时 %dms，响应摘要：%s", method, targetPath, res.DurationMs, truncateText(res.BodySample, 200)),
			ResourceID: fmt.Sprintf("cron:%d", cronRec.Id),
		})
	}
	cpuCores, memMB, minScale := billing.ParseAppResources(appRec.ScaleConfigJson)
	durSec := time.Since(started).Seconds()
	if durSec < 0.001 {
		durSec = 0.001
	}
	billing.DefaultMeter().RecordFunctionComputeUsage(ctx, &billing.AppOwnerMeta{
		AppID:       appRec.Id,
		WorkspaceID: ws.Id,
		OwnerUserID: ws.OwnerUserId,
		PoolID:      appRec.PoolId,
		CPUCores:    cpuCores,
		MemoryMB:    memMB,
		MinScale:    minScale,
	}, 1, cpuCores*durSec, 0, (float64(memMB)/1024.0)*durSec, 0, respTotalBytes)
	telemetry.Default().RecordGatewayRequest(telemetry.GatewayRequestRecord{
		UserID:      ws.OwnerUserId,
		WorkspaceID: ws.Id,
		AppID:       appRec.Id,
		Workspace:   ws.Slug,
		App:         appRec.Slug,
		Category:    telemetry.CategoryCron,
		Method:      method,
		Path:        targetPath,
		Status:      resp.StatusCode,
		LatencyMs:   float64(res.DurationMs),
		EgressBytes: respTotalBytes,
	})
	persistCronResult(ctx, cronRec.Id, res)
	return res
}

func persistCronResult(ctx context.Context, cronID int64, res TriggerResult) {
	_, _ = dao.AppCrons.Ctx(ctx).
		Where(do.AppCrons{Id: cronID}).
		Data(do.AppCrons{
			LastRunAt:      gtime.Now(),
			LastStatusCode: res.StatusCode,
			LastDurationMs: res.DurationMs,
			LastError:      truncateText(res.Error, 500),
		}).Update()
}

func truncateText(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen])
}

func baseDomain() string {
	return sysconfig.DefaultDomain()
}
