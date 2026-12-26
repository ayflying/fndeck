package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestRolloutNodesOrderedCanaryAndSequential(t *testing.T) {
	targets := []rolloutNodeTarget{
		{node: &entity.Nodes{Id: 1, Name: "node-1"}, minScale: 1, maxScale: 2},
		{node: &entity.Nodes{Id: 2, Name: "node-2"}, minScale: 1, maxScale: 2},
		{node: &entity.Nodes{Id: 3, Name: "node-3"}, minScale: 1, maxScale: 2},
	}

	// 场景 1：3 台节点逐台按序滚动全部成功
	var order []string
	res, succ, fail, err, logs := rolloutNodesOrdered(targets, 1, func(tgt rolloutNodeTarget) (*tunnel.ApplyReleaseResult, error) {
		order = append(order, tgt.node.Name)
		return &tunnel.ApplyReleaseResult{Status: "running", Replicas: tgt.minScale, BuildLogs: "ok-" + tgt.node.Name}, nil
	})
	if err != nil || succ != 3 || fail != 0 || res == nil {
		t.Fatalf("全部成功场景结果异常: succ=%d fail=%d err=%v res=%+v", succ, fail, err, res)
	}
	if strings.Join(order, ",") != "node-1,node-2,node-3" {
		t.Fatalf("应严格按 node-1 -> node-2 -> node-3 顺序滚动，实际=%v", order)
	}
	if !strings.Contains(logs, "ok-node-1") || !strings.Contains(logs, "ok-node-3") {
		t.Fatalf("应汇总各节点滚动日志，实际=%s", logs)
	}

	// 场景 2：首节点（金丝雀）失败时立即短路中止，绝不触碰后续节点
	order = nil
	_, succ, fail, err, logs = rolloutNodesOrdered(targets, 1, func(tgt rolloutNodeTarget) (*tunnel.ApplyReleaseResult, error) {
		order = append(order, tgt.node.Name)
		if tgt.node.Name == "node-1" {
			return nil, errors.New("health check timeout")
		}
		return &tunnel.ApplyReleaseResult{Status: "running", Replicas: 1}, nil
	})
	if err == nil || succ != 0 || fail != 1 {
		t.Fatalf("金丝雀失败场景异常: succ=%d fail=%d err=%v", succ, fail, err)
	}
	if len(order) != 1 || order[0] != "node-1" {
		t.Fatalf("首节点失败后必须立即中止，不得再更新其他节点，实际=%v", order)
	}
	if !strings.Contains(logs, "已中止其余 2 台节点的滚动更新") {
		t.Fatalf("日志应明确记录已中止其余节点滚动，实际=%s", logs)
	}

	// 场景 3：第 1 台成功、第 2 台失败、第 3 台成功 -> 准确上报 failCount=1 不吞错
	order = nil
	_, succ, fail, err, _ = rolloutNodesOrdered(targets, 1, func(tgt rolloutNodeTarget) (*tunnel.ApplyReleaseResult, error) {
		order = append(order, tgt.node.Name)
		if tgt.node.Name == "node-2" {
			return nil, errors.New("disk full")
		}
		return &tunnel.ApplyReleaseResult{Status: "running", Replicas: 1}, nil
	})
	if err == nil || succ != 2 || fail != 1 {
		t.Fatalf("部分失败场景应准确统计 succ=2 fail=1 且返回错误: succ=%d fail=%d err=%v", succ, fail, err)
	}
}
