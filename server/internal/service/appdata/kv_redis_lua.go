package appdata

import (
	"github.com/redis/go-redis/v9"
)

// 以下 4 段均为极短 O(1) Redis Lua 脚本（无循环、无 SCAN），由 go-redis 自动缓存并通过 EVALSHA 执行：
//   - 所有 KEYS 均携带相同 Cluster Hash Tag `{app:<appID>}`（数据键 fnd:kv:{app:<id>}:<k> 与容量键 fnd:kvmeta:{app:<id>}:bytes），
//     确保在 Redis 单机、哨兵及 Redis Cluster 分片模式下均可 1 次 RTT 原子执行。

// luaKVPut 原子执行：校验 NX / 乐观锁 CAS 版本号 → 校验 O(1) 容量上限 → 写入带递增版本号的信封 → 更新应用字节用量。
// KEYS[1]: dataKey, KEYS[2]: bytesMetaKey
// ARGV[1]: valJSON, ARGV[2]: updatedAtRFC3339, ARGV[3]: ttlSec, ARGV[4]: nx(0/1), ARGV[5]: expectedVer, ARGV[6]: maxAppBytes
var luaKVPut = redis.NewScript(`
local dataKey = KEYS[1]
local metaKey = KEYS[2]
local valJSON = ARGV[1]
local updatedAt = ARGV[2]
local ttlSec = tonumber(ARGV[3]) or 0
local nx = tonumber(ARGV[4]) or 0
local expectedVer = tonumber(ARGV[5]) or 0
local maxAppBytes = tonumber(ARGV[6]) or 0

local oldRaw = redis.call('GET', dataKey)
local oldLen = 0
local curVer = 0

if oldRaw then
  oldLen = #oldRaw
  if nx == 1 then
    return {'ERR_NX', 0}
  end
  local ok, env = pcall(cjson.decode, oldRaw)
  if ok and type(env) == 'table' and tonumber(env['ver']) then
    curVer = tonumber(env['ver'])
  else
    curVer = 1
  end
end

if expectedVer > 0 then
  if (not oldRaw) or curVer ~= expectedVer then
    return {'ERR_CAS', curVer}
  end
end

local newVer = curVer + 1
local newRaw = '{"v":' .. valJSON .. ',"u":' .. cjson.encode(updatedAt) .. ',"ver":' .. tostring(newVer) .. '}'
local delta = #newRaw - oldLen
local curBytes = tonumber(redis.call('GET', metaKey)) or 0
local nextBytes = curBytes + delta
if nextBytes < 0 then nextBytes = 0 end

if maxAppBytes > 0 and delta > 0 and nextBytes > maxAppBytes then
  return {'ERR_QUOTA', curBytes}
end

if ttlSec > 0 then
  redis.call('SET', dataKey, newRaw, 'EX', ttlSec)
else
  redis.call('SET', dataKey, newRaw)
end
redis.call('SET', metaKey, tostring(nextBytes))
return {'OK', newVer}
`)

// luaKVPatch 原子执行：读取旧 JSON 对象 → 校验 CAS 版本号 → 合并 fields 并移除 removeFields → 校验单值与总容量上限 → 写回并递增版本。
// KEYS[1]: dataKey, KEYS[2]: bytesMetaKey
// ARGV[1]: fieldsJSON(对象或空串), ARGV[2]: removeJSON(数组或空串), ARGV[3]: updatedAtRFC3339, ARGV[4]: ttlSec,
// ARGV[5]: expectedVer, ARGV[6]: maxValBytes, ARGV[7]: maxAppBytes
var luaKVPatch = redis.NewScript(`
local dataKey = KEYS[1]
local metaKey = KEYS[2]
local fieldsJSON = ARGV[1]
local removeJSON = ARGV[2]
local updatedAt = ARGV[3]
local ttlSec = tonumber(ARGV[4]) or 0
local expectedVer = tonumber(ARGV[5]) or 0
local maxValBytes = tonumber(ARGV[6]) or 262144
local maxAppBytes = tonumber(ARGV[7]) or 0

if cjson.encode_empty_table_as_object then
  cjson.encode_empty_table_as_object(true)
end

local oldRaw = redis.call('GET', dataKey)
local oldLen = 0
local curVer = 0
local obj = {}
local keepPTTL = -1

if oldRaw then
  oldLen = #oldRaw
  keepPTTL = redis.call('PTTL', dataKey)
  local ok, env = pcall(cjson.decode, oldRaw)
  if ok and type(env) == 'table' and env['v'] ~= nil and env['u'] ~= nil then
    curVer = tonumber(env['ver']) or 1
    if type(env['v']) ~= 'table' or (#env['v'] > 0 and next(env['v']) == 1) then
      return {'ERR_NOT_OBJECT', 0}
    end
    obj = env['v']
  elseif ok and type(env) == 'table' then
    curVer = 1
    obj = env
  else
    return {'ERR_NOT_OBJECT', 0}
  end
end

if expectedVer > 0 then
  if (not oldRaw) or curVer ~= expectedVer then
    return {'ERR_CAS', curVer}
  end
end

if fieldsJSON ~= '' then
  local okF, patchMap = pcall(cjson.decode, fieldsJSON)
  if (not okF) or type(patchMap) ~= 'table' then
    return {'ERR_INVALID_FIELDS', 0}
  end
  for k, v in pairs(patchMap) do
    obj[k] = v
  end
end

if removeJSON ~= '' then
  local okR, remList = pcall(cjson.decode, removeJSON)
  if okR and type(remList) == 'table' then
    for _, k in ipairs(remList) do
      obj[k] = nil
    end
  end
end

local mergedJSON = '{}'
if next(obj) ~= nil then
  mergedJSON = cjson.encode(obj)
end
if #mergedJSON > maxValBytes then
  return {'ERR_VALUE_TOO_LARGE', #mergedJSON}
end

local newVer = curVer + 1
local newRaw = '{"v":' .. mergedJSON .. ',"u":' .. cjson.encode(updatedAt) .. ',"ver":' .. tostring(newVer) .. '}'
local delta = #newRaw - oldLen
local curBytes = tonumber(redis.call('GET', metaKey)) or 0
local nextBytes = curBytes + delta
if nextBytes < 0 then nextBytes = 0 end

if maxAppBytes > 0 and delta > 0 and nextBytes > maxAppBytes then
  return {'ERR_QUOTA', curBytes}
end

local outPTTL = -1
if ttlSec > 0 then
  redis.call('SET', dataKey, newRaw, 'EX', ttlSec)
  outPTTL = ttlSec * 1000
elseif keepPTTL > 0 then
  redis.call('SET', dataKey, newRaw, 'PX', keepPTTL)
  outPTTL = keepPTTL
else
  redis.call('SET', dataKey, newRaw)
end
redis.call('SET', metaKey, tostring(nextBytes))
return {'OK', newVer, mergedJSON, outPTTL}
`)

// luaKVIncr 原子执行整数增减并维护版本号与 O(1) 容量字节统计。
// KEYS[1]: dataKey, KEYS[2]: bytesMetaKey
// ARGV[1]: delta, ARGV[2]: updatedAtRFC3339, ARGV[3]: ttlSec, ARGV[4]: maxAppBytes
var luaKVIncr = redis.NewScript(`
local dataKey = KEYS[1]
local metaKey = KEYS[2]
local delta = tonumber(ARGV[1]) or 1
local updatedAt = ARGV[2]
local ttlSec = tonumber(ARGV[3]) or 0
local maxAppBytes = tonumber(ARGV[4]) or 0

local oldRaw = redis.call('GET', dataKey)
local oldLen = 0
local curVer = 0
local curVal = 0
local keepPTTL = -1

if oldRaw then
  oldLen = #oldRaw
  keepPTTL = redis.call('PTTL', dataKey)
  local ok, env = pcall(cjson.decode, oldRaw)
  if ok and type(env) == 'table' and env['v'] ~= nil and env['u'] ~= nil then
    curVer = tonumber(env['ver']) or 1
    if type(env['v']) ~= 'number' then
      return {'ERR_NOT_NUMBER', 0}
    end
    curVal = env['v']
  elseif tonumber(oldRaw) then
    curVer = 1
    curVal = tonumber(oldRaw)
  else
    return {'ERR_NOT_NUMBER', 0}
  end
end

local nextVal = curVal + delta
local newVer = curVer + 1
local valStr = string.format('%.0f', nextVal)
local newRaw = '{"v":' .. valStr .. ',"u":' .. cjson.encode(updatedAt) .. ',"ver":' .. tostring(newVer) .. '}'
local byteDelta = #newRaw - oldLen
local curBytes = tonumber(redis.call('GET', metaKey)) or 0
local nextBytes = curBytes + byteDelta
if nextBytes < 0 then nextBytes = 0 end

if maxAppBytes > 0 and byteDelta > 0 and nextBytes > maxAppBytes then
  return {'ERR_QUOTA', curBytes}
end

local outPTTL = -1
if ttlSec > 0 then
  redis.call('SET', dataKey, newRaw, 'EX', ttlSec)
  outPTTL = ttlSec * 1000
elseif keepPTTL > 0 then
  redis.call('SET', dataKey, newRaw, 'PX', keepPTTL)
  outPTTL = keepPTTL
else
  redis.call('SET', dataKey, newRaw)
end
redis.call('SET', metaKey, tostring(nextBytes))
return {'OK', newVer, valStr, outPTTL}
`)

// luaKVDelete 原子执行删除（可选 expectedVer 校验防误删他人租约锁）并 O(1) 扣减应用容量字节数。
// KEYS[1]: dataKey, KEYS[2]: bytesMetaKey
// ARGV[1]: expectedVer
var luaKVDelete = redis.NewScript(`
local dataKey = KEYS[1]
local metaKey = KEYS[2]
local expectedVer = tonumber(ARGV[1]) or 0

local oldRaw = redis.call('GET', dataKey)
if not oldRaw then
  if expectedVer > 0 then
    return {'ERR_CAS', 0}
  end
  return {'OK', 0}
end

local curVer = 1
local ok, env = pcall(cjson.decode, oldRaw)
if ok and type(env) == 'table' and tonumber(env['ver']) then
  curVer = tonumber(env['ver'])
end

if expectedVer > 0 and curVer ~= expectedVer then
  return {'ERR_CAS', curVer}
end

local oldLen = #oldRaw
redis.call('DEL', dataKey)
local curBytes = tonumber(redis.call('GET', metaKey)) or 0
local nextBytes = curBytes - oldLen
if nextBytes < 0 then nextBytes = 0 end
redis.call('SET', metaKey, tostring(nextBytes))
return {'OK', 1}
`)
