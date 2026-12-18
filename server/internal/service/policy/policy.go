// Package policy 统一计算用户在所属用户组下的有效资源配额与授权节点池白名单。
package policy

import (
	"context"
	"encoding/json"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// GroupQuotaPayload 与 user_groups.quota_json 保持字段一致。
type GroupQuotaPayload struct {
	MaxApps          int     `json:"max_apps"`
	MaxReplicas      int     `json:"max_replicas"`
	MaxCPUCores      float64 `json:"max_cpu_cores"`
	MaxMemoryMB      int     `json:"max_memory_mb"`
	AllowCustomImage bool    `json:"allow_custom_image"`
	AllowPostgres    bool    `json:"allow_postgres"`
}

// EffectivePolicy 描述非超管用户的聚合配额与节点池授权边界。
type EffectivePolicy struct {
	HasGroups        bool
	MaxApps          int
	MaxReplicas      int
	MaxCPUCores      float64
	MaxMemoryMB      int
	AllowCustomImage bool
	AllowPostgres    bool
	AllowedPoolIDs   map[int64]bool
}

// DefaultPolicy 返回未加入任何用户组时的平台安全默认策略（保持向后兼容）。
func DefaultPolicy() *EffectivePolicy {
	return &EffectivePolicy{
		HasGroups:        false,
		MaxApps:          20,
		MaxReplicas:      5,
		MaxCPUCores:      2.0,
		MaxMemoryMB:      1024,
		AllowCustomImage: false,
		AllowPostgres:    true,
		AllowedPoolIDs:   map[int64]bool{},
	}
}

// MergeGroups 按“多组取并集/最高配额”合并用户所属的全部用户组策略。
func MergeGroups(groups []*entity.UserGroups) *EffectivePolicy {
	if len(groups) == 0 {
		return DefaultPolicy()
	}
	res := &EffectivePolicy{
		HasGroups:      true,
		AllowedPoolIDs: make(map[int64]bool),
	}
	for _, g := range groups {
		if g == nil {
			continue
		}
		var q GroupQuotaPayload
		if g.QuotaJson != "" {
			_ = json.Unmarshal([]byte(g.QuotaJson), &q)
		}
		if q.MaxApps > res.MaxApps {
			res.MaxApps = q.MaxApps
		}
		if q.MaxReplicas > res.MaxReplicas {
			res.MaxReplicas = q.MaxReplicas
		}
		if q.MaxCPUCores > res.MaxCPUCores {
			res.MaxCPUCores = q.MaxCPUCores
		}
		if q.MaxMemoryMB > res.MaxMemoryMB {
			res.MaxMemoryMB = q.MaxMemoryMB
		}
		if q.AllowCustomImage {
			res.AllowCustomImage = true
		}
		if q.AllowPostgres {
			res.AllowPostgres = true
		}
		var poolIDs []int64
		if g.AllowedPoolIds != "" {
			_ = json.Unmarshal([]byte(g.AllowedPoolIds), &poolIDs)
		}
		for _, pid := range poolIDs {
			if pid > 0 {
				res.AllowedPoolIDs[pid] = true
			}
		}
	}
	// 兜底防 0 值导致配置残缺
	if res.MaxApps <= 0 {
		res.MaxApps = 20
	}
	if res.MaxReplicas <= 0 {
		res.MaxReplicas = 5
	}
	if res.MaxCPUCores <= 0 {
		res.MaxCPUCores = 2.0
	}
	if res.MaxMemoryMB <= 0 {
		res.MaxMemoryMB = 512
	}
	return res
}

// ResolveUserPolicy 从数据库加载指定用户所属的全部有效用户组并合并配额策略。
func ResolveUserPolicy(ctx context.Context, userID int64) (*EffectivePolicy, error) {
	if userID <= 0 {
		return DefaultPolicy(), nil
	}
	var links []*entity.UserGroupMembers
	if err := dao.UserGroupMembers.Ctx(ctx).Where(do.UserGroupMembers{UserId: userID}).Scan(&links); err != nil {
		return DefaultPolicy(), err
	}
	if len(links) == 0 {
		return DefaultPolicy(), nil
	}
	groupIDs := make([]int64, 0, len(links))
	for _, l := range links {
		groupIDs = append(groupIDs, l.GroupId)
	}
	var groups []*entity.UserGroups
	if err := dao.UserGroups.Ctx(ctx).WhereIn(dao.UserGroups.Columns().Id, groupIDs).Scan(&groups); err != nil {
		return DefaultPolicy(), err
	}
	return MergeGroups(groups), nil
}
