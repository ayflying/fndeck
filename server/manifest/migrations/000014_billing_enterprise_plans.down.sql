-- 回滚 000014 迁移：仅移除尚未被应用订阅引用的 4 档新增高阶商业套餐模板

DELETE FROM billing_plans
WHERE code IN ('enterprise_plus', 'team_advanced', 'team_flagship', 'enterprise_ultimate')
  AND NOT EXISTS (
      SELECT 1 FROM app_subscriptions s WHERE s.plan_id = billing_plans.id
  );
