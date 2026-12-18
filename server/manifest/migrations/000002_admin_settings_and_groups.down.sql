-- fndeck 000002 回滚：删除用户组成员表、用户组表与系统动态配置表
DROP TABLE IF EXISTS user_group_members;
DROP TABLE IF EXISTS user_groups;
DROP TABLE IF EXISTS system_settings;
