-- fndeck 000004 迁移：新增个人账号按量计费域（计费账户、每日资源上限、小时账单明细、不可变资金流水）

-- =====================================================================
-- 1. user_billing_accounts（用户个人计费账户表）
-- =====================================================================
CREATE TABLE user_billing_accounts (
    id                   BIGSERIAL   PRIMARY KEY,
    user_id              BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    balance_micro        BIGINT      NOT NULL DEFAULT 0,
    free_credit_micro    BIGINT      NOT NULL DEFAULT 0,
    credit_limit_micro   BIGINT      NOT NULL DEFAULT 0,
    total_consumed_micro BIGINT      NOT NULL DEFAULT 0,
    status               VARCHAR(32) NOT NULL DEFAULT 'active',
    overdue_since        TIMESTAMPTZ NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uk_user_billing_accounts_user_id ON user_billing_accounts (user_id);
CREATE INDEX        idx_user_billing_accounts_status  ON user_billing_accounts (status);

COMMENT ON TABLE  user_billing_accounts                      IS '用户个人计费账户表（按空间所有者个人账号统一结算，金额单位为微元，1元=1,000,000微元）';
COMMENT ON COLUMN user_billing_accounts.id                   IS '计费账户主键 ID';
COMMENT ON COLUMN user_billing_accounts.user_id              IS '关联个人用户 ID（全局唯一）';
COMMENT ON COLUMN user_billing_accounts.balance_micro        IS '正式可用余额（微元，可为负数表示欠费）';
COMMENT ON COLUMN user_billing_accounts.free_credit_micro    IS '赠送体验金或免费抵扣额度（微元，结算时优先扣减）';
COMMENT ON COLUMN user_billing_accounts.credit_limit_micro   IS '允许透支信用额度（微元）';
COMMENT ON COLUMN user_billing_accounts.total_consumed_micro IS '历史累计已出账消费总额（微元）';
COMMENT ON COLUMN user_billing_accounts.status               IS '账户状态：active（正常）/ overdue（欠费停服）/ frozen（人工冻结）';
COMMENT ON COLUMN user_billing_accounts.overdue_since        IS '首次进入欠费状态的时间';
COMMENT ON COLUMN user_billing_accounts.created_at           IS '创建时间';
COMMENT ON COLUMN user_billing_accounts.updated_at           IS '更新时间';

-- =====================================================================
-- 2. billing_daily_limits（按量计费每日资源上限表）
-- =====================================================================
CREATE TABLE billing_daily_limits (
    id                    BIGSERIAL        PRIMARY KEY,
    user_id               BIGINT           NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    app_id                BIGINT           NOT NULL DEFAULT 0,
    max_daily_gbs         DOUBLE PRECISION NOT NULL DEFAULT 0,
    max_daily_invocations BIGINT           NOT NULL DEFAULT 0,
    max_daily_egress_mb   BIGINT           NOT NULL DEFAULT 0,
    max_daily_ru          BIGINT           NOT NULL DEFAULT 0,
    max_daily_wu          BIGINT           NOT NULL DEFAULT 0,
    max_storage_mb        BIGINT           NOT NULL DEFAULT 0,
    enabled               BOOLEAN          NOT NULL DEFAULT TRUE,
    created_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uk_billing_daily_limits_user_app ON billing_daily_limits (user_id, app_id);
CREATE INDEX        idx_billing_daily_limits_app_id   ON billing_daily_limits (app_id);

COMMENT ON TABLE  billing_daily_limits                       IS '按量计费每日资源上限表（防止死循环或恶意刷接口产生不可控扣费，0 表示不限制）';
COMMENT ON COLUMN billing_daily_limits.id                    IS '上限配置主键 ID';
COMMENT ON COLUMN billing_daily_limits.user_id               IS '所属个人用户 ID';
COMMENT ON COLUMN billing_daily_limits.app_id                IS '目标应用 ID（0 表示个人账号级全局上限）';
COMMENT ON COLUMN billing_daily_limits.max_daily_gbs         IS '云函数每日最大资源使用量（GBs，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_daily_invocations IS '云函数每日最大调用次数（0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_daily_egress_mb   IS '云函数每日最大出网流量（MB，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_daily_ru          IS '内置数据层每日最大读操作量（RU，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_daily_wu          IS '内置数据层每日最大写操作量（WU，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_storage_mb        IS '内置数据层最大累计存储容量（MB，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.enabled               IS '是否启用该上限拦截规则';
COMMENT ON COLUMN billing_daily_limits.created_at            IS '创建时间';
COMMENT ON COLUMN billing_daily_limits.updated_at            IS '更新时间';

-- =====================================================================
-- 3. billing_usage_hourly（小时级用量与账单明细表）
-- =====================================================================
CREATE TABLE billing_usage_hourly (
    id                    BIGSERIAL        PRIMARY KEY,
    hour_bucket           TIMESTAMPTZ      NOT NULL,
    user_id               BIGINT           NOT NULL,
    workspace_id          BIGINT           NOT NULL,
    app_id                BIGINT           NOT NULL,
    pool_id               BIGINT           NOT NULL DEFAULT 0,
    pool_multiplier       DOUBLE PRECISION NOT NULL DEFAULT 1.0,
    fn_invocations        BIGINT           NOT NULL DEFAULT 0,
    fn_gbs                DOUBLE PRECISION NOT NULL DEFAULT 0,
    fn_idle_gbs           DOUBLE PRECISION NOT NULL DEFAULT 0,
    fn_egress_bytes       BIGINT           NOT NULL DEFAULT 0,
    db_storage_bytes      BIGINT           NOT NULL DEFAULT 0,
    db_ru                 BIGINT           NOT NULL DEFAULT 0,
    db_wu                 BIGINT           NOT NULL DEFAULT 0,
    cost_fn_micro         BIGINT           NOT NULL DEFAULT 0,
    cost_db_micro         BIGINT           NOT NULL DEFAULT 0,
    cost_total_micro      BIGINT           NOT NULL DEFAULT 0,
    pricing_snapshot_json JSONB            NOT NULL DEFAULT '{}'::jsonb,
    settled_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    created_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ      NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uk_billing_usage_hourly_bucket_app  ON billing_usage_hourly (hour_bucket, app_id);
CREATE INDEX        idx_billing_usage_hourly_user_bucket ON billing_usage_hourly (user_id, hour_bucket DESC);
CREATE INDEX        idx_billing_usage_hourly_ws_bucket   ON billing_usage_hourly (workspace_id, hour_bucket DESC);

COMMENT ON TABLE  billing_usage_hourly                       IS '小时级资源用量与按量账单明细表（保留历史财务快照，不随应用删除级联清除）';
COMMENT ON COLUMN billing_usage_hourly.id                    IS '小时账单主键 ID';
COMMENT ON COLUMN billing_usage_hourly.hour_bucket           IS '整点小时槽位时间';
COMMENT ON COLUMN billing_usage_hourly.user_id               IS '结算个人用户 ID（空间所有者）';
COMMENT ON COLUMN billing_usage_hourly.workspace_id          IS '所属工作空间 ID';
COMMENT ON COLUMN billing_usage_hourly.app_id                IS '对应应用 ID';
COMMENT ON COLUMN billing_usage_hourly.pool_id               IS '结算时所属节点池 ID';
COMMENT ON COLUMN billing_usage_hourly.pool_multiplier       IS '结算时节点池费率倍率快照';
COMMENT ON COLUMN billing_usage_hourly.fn_invocations        IS '本小时云函数有效调用次数';
COMMENT ON COLUMN billing_usage_hourly.fn_gbs                IS '本小时云函数活跃资源使用量（GBs）';
COMMENT ON COLUMN billing_usage_hourly.fn_idle_gbs           IS '本小时云函数常驻保活使用量（GBs）';
COMMENT ON COLUMN billing_usage_hourly.fn_egress_bytes       IS '本小时云函数网关出网流量（字节）';
COMMENT ON COLUMN billing_usage_hourly.db_storage_bytes      IS '本小时采样的数据层存储占用均值（字节）';
COMMENT ON COLUMN billing_usage_hourly.db_ru                 IS '本小时数据层读操作量（RU）';
COMMENT ON COLUMN billing_usage_hourly.db_wu                 IS '本小时数据层写操作量（WU）';
COMMENT ON COLUMN billing_usage_hourly.cost_fn_micro         IS '本小时云函数计算部分费用（微元）';
COMMENT ON COLUMN billing_usage_hourly.cost_db_micro         IS '本小时内置数据层部分费用（微元）';
COMMENT ON COLUMN billing_usage_hourly.cost_total_micro      IS '本小时合计应付费用（微元）';
COMMENT ON COLUMN billing_usage_hourly.pricing_snapshot_json IS '结算时刻生效单价快照 JSON（用于历史对账）';
COMMENT ON COLUMN billing_usage_hourly.settled_at            IS '结算完成时间';
COMMENT ON COLUMN billing_usage_hourly.created_at            IS '创建时间';
COMMENT ON COLUMN billing_usage_hourly.updated_at            IS '更新时间';

-- =====================================================================
-- 4. billing_ledger（不可变资金与调账流水表）
-- =====================================================================
CREATE TABLE billing_ledger (
    id                      BIGSERIAL    PRIMARY KEY,
    user_id                 BIGINT       NOT NULL,
    entry_type              VARCHAR(32)  NOT NULL,
    amount_micro            BIGINT       NOT NULL,
    free_credit_delta_micro BIGINT       NOT NULL DEFAULT 0,
    balance_after_micro     BIGINT       NOT NULL,
    free_credit_after_micro BIGINT       NOT NULL DEFAULT 0,
    ref_key                 VARCHAR(128) NOT NULL,
    operator_user_id        BIGINT       NOT NULL DEFAULT 0,
    remark                  VARCHAR(255) NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uk_billing_ledger_ref_key ON billing_ledger (ref_key);
CREATE INDEX        idx_billing_ledger_user   ON billing_ledger (user_id, id DESC);

COMMENT ON TABLE  billing_ledger                         IS '不可变资金与调账流水表（只追加记录扣费、体验金发放、人工调账及未来在线充值）';
COMMENT ON COLUMN billing_ledger.id                      IS '流水主键 ID';
COMMENT ON COLUMN billing_ledger.user_id                 IS '个人用户 ID';
COMMENT ON COLUMN billing_ledger.entry_type              IS '流水类型：usage_charge / admin_adjust / grant_credit / credit_limit / recharge / plan_purchase / plan_refund';
COMMENT ON COLUMN billing_ledger.amount_micro            IS '正式余额变动金额（微元，正数入账、负数扣费）';
COMMENT ON COLUMN billing_ledger.free_credit_delta_micro IS '赠送体验金变动金额（微元，正数发放、负数抵扣）';
COMMENT ON COLUMN billing_ledger.balance_after_micro     IS '变动后正式余额快照（微元）';
COMMENT ON COLUMN billing_ledger.free_credit_after_micro IS '变动后体验金快照（微元）';
COMMENT ON COLUMN billing_ledger.ref_key                 IS '幂等业务关联键（如 hourly:2026122015:u12、adjust:<uuid>）';
COMMENT ON COLUMN billing_ledger.operator_user_id        IS '操作人用户 ID（系统自动结算为 0）';
COMMENT ON COLUMN billing_ledger.remark                  IS '中文摘要说明';
COMMENT ON COLUMN billing_ledger.created_at              IS '入账时间';
