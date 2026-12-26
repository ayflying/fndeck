-- fndeck 000018 回滚：移除 app_releases.command_json 字段。

ALTER TABLE app_releases
    DROP COLUMN IF EXISTS command_json;
