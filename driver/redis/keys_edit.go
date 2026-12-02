package redis

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/redis/go-redis/v9"

	"db-g/engine"
)

// listSentinel 是按索引改列表时用来标记目标元素的随机串；碰撞概率可忽略。
func listSentinel(kind string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "db-g:list-" + kind + ":" + hex.EncodeToString(b[:]), nil
}

const (
	// Redis 没有按索引删除/插入；用唯一哨兵定位目标元素，Lua 保证原子。
	listDeleteScript = `local v = redis.call('LINDEX', KEYS[1], ARGV[1])
if v == false then return redis.error_reply('list index out of range') end
redis.call('LSET', KEYS[1], ARGV[1], ARGV[2])
redis.call('LREM', KEYS[1], 1, ARGV[2])
return 1`
	listInsertScript = `local p = redis.call('LINDEX', KEYS[1], ARGV[1])
if p == false then return redis.error_reply('list index out of range') end
redis.call('LSET', KEYS[1], ARGV[1], ARGV[2])
redis.call('LINSERT', KEYS[1], ARGV[3], ARGV[2], ARGV[4])
if ARGV[3] == 'BEFORE' then
  redis.call('LSET', KEYS[1], tonumber(ARGV[1]) + 1, p)
else
  redis.call('LSET', KEYS[1], tonumber(ARGV[1]), p)
end
return 1`
)

func deletedBefore(deletes []int64, index int64) int64 {
	var n int64
	for _, d := range deletes {
		if d < index {
			n++
		}
	}
	return n
}

// fingerprintConn 同时适用于 *redis.Client 与 *redis.Tx（WATCH 事务内检查指纹）。
type fingerprintConn interface {
	Dump(ctx context.Context, key string) *redis.StringCmd
	Type(ctx context.Context, key string) *redis.StatusCmd
	Get(ctx context.Context, key string) *redis.StringCmd
	HGetAll(ctx context.Context, key string) *redis.MapStringStringCmd
	LRange(ctx context.Context, key string, start, stop int64) *redis.StringSliceCmd
	SMembers(ctx context.Context, key string) *redis.StringSliceCmd
	ZRangeWithScores(ctx context.Context, key string, start, stop int64) *redis.ZSliceCmd
	XRange(ctx context.Context, stream, start, stop string) *redis.XMessageSliceCmd
}

func keyFingerprint(ctx context.Context, c fingerprintConn, key string) (string, error) {
	dump, err := c.Dump(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err == nil {
		sum := sha256.Sum256([]byte(dump))
		return hex.EncodeToString(sum[:]), nil
	}
	// 某些代理/精简服务端不开放 DUMP：退回按类型读取内容做哈希，仍能检测冲突。
	return fallbackFingerprint(ctx, c, key)
}

func fallbackFingerprint(ctx context.Context, c fingerprintConn, key string) (string, error) {
	typ, err := c.Type(ctx, key).Result()
	if err != nil {
		return "", err
	}
	if typ == "" || typ == "none" {
		return "", nil
	}
	h := sha256.New()
	_, _ = h.Write([]byte(typ))
	_, _ = h.Write([]byte{0})
	switch typ {
	case "string":
		v, err := c.Get(ctx, key).Result()
		if err != nil {
			return "", err
		}
		_, _ = h.Write([]byte(v))
	case "hash":
		m, err := c.HGetAll(ctx, key).Result()
		if err != nil {
			return "", err
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			_, _ = h.Write([]byte(k))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(m[k]))
			_, _ = h.Write([]byte{0})
		}
	case "list":
		v, err := c.LRange(ctx, key, 0, -1).Result()
		if err != nil {
			return "", err
		}
		for _, s := range v {
			_, _ = h.Write([]byte(s))
			_, _ = h.Write([]byte{0})
		}
	case "set":
		v, err := c.SMembers(ctx, key).Result()
		if err != nil {
			return "", err
		}
		sort.Strings(v)
		for _, s := range v {
			_, _ = h.Write([]byte(s))
			_, _ = h.Write([]byte{0})
		}
	case "zset":
		v, err := c.ZRangeWithScores(ctx, key, 0, -1).Result()
		if err != nil {
			return "", err
		}
		for _, z := range v {
			_, _ = h.Write([]byte(fmt.Sprint(z.Member)))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(strconv.FormatFloat(z.Score, 'g', -1, 64)))
			_, _ = h.Write([]byte{0})
		}
	case "stream":
		msgs, err := c.XRange(ctx, key, "-", "+").Result()
		if err != nil {
			return "", err
		}
		for _, msg := range msgs {
			_, _ = h.Write([]byte(msg.ID))
			_, _ = h.Write([]byte{0})
			fields := make([]string, 0, len(msg.Values))
			for f := range msg.Values {
				fields = append(fields, f)
			}
			sort.Strings(fields)
			for _, f := range fields {
				_, _ = h.Write([]byte(f))
				_, _ = h.Write([]byte{0})
				_, _ = h.Write([]byte(fmt.Sprint(msg.Values[f])))
				_, _ = h.Write([]byte{0})
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *session) EditKey(ctx context.Context, database, key string, edit engine.KeyEdit) error {
	client, _, err := s.dbClient(database)
	if err != nil {
		return err
	}
	return client.Watch(ctx, func(tx *redis.Tx) error {
		if !edit.Force {
			fp, err := keyFingerprint(ctx, tx, key)
			if err != nil {
				return err
			}
			if fp != edit.Expect {
				return engine.ErrKeyChanged
			}
		}
		typ, err := tx.Type(ctx, key).Result()
		if err != nil {
			return err
		}
		if typ == "none" {
			return engine.ErrKeyChanged
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			return applyKeyEdit(ctx, pipe, typ, key, edit)
		})
		return err
	}, key)
}

func applyKeyEdit(ctx context.Context, pipe redis.Pipeliner, typ, key string, edit engine.KeyEdit) error {
	switch edit.Op {
	case engine.KeyReplaceValue:
		if typ != "string" {
			return fmt.Errorf("redis: key is %s, not string", typ)
		}
		pipe.Set(ctx, key, edit.Value, redis.KeepTTL)
	case engine.KeySetEntries:
		switch typ {
		case "hash":
			var vals []any
			for _, e := range edit.Entries {
				if e.Deleted {
					if e.Orig != "" {
						pipe.HDel(ctx, key, e.Orig)
					}
					continue
				}
				if e.Orig != "" && e.Orig != e.Field {
					pipe.HDel(ctx, key, e.Orig)
				}
				if e.Field != "" {
					vals = append(vals, e.Field, e.Value)
				}
			}
			if len(vals) > 0 {
				pipe.HSet(ctx, key, vals...)
			}
		case "set":
			for _, e := range edit.Entries {
				if e.Deleted {
					if e.Orig != "" {
						pipe.SRem(ctx, key, e.Orig)
					}
					continue
				}
				if e.Orig != "" && e.Orig != e.Field {
					pipe.SRem(ctx, key, e.Orig)
				}
				if e.Field != "" {
					pipe.SAdd(ctx, key, e.Field)
				}
			}
		case "zset":
			for _, e := range edit.Entries {
				if e.Deleted {
					if e.Orig != "" {
						pipe.ZRem(ctx, key, e.Orig)
					}
					continue
				}
				if e.Orig != "" && e.Orig != e.Field {
					pipe.ZRem(ctx, key, e.Orig)
				}
				if e.Field != "" {
					pipe.ZAdd(ctx, key, redis.Z{Score: e.Score, Member: e.Field})
				}
			}
		default:
			return fmt.Errorf("redis: key is %s, not a collection", typ)
		}
	case engine.KeyDeleteEntries:
		fields := make([]string, 0, len(edit.Entries))
		anyFields := make([]any, 0, len(edit.Entries))
		for _, e := range edit.Entries {
			if e.Field != "" {
				fields = append(fields, e.Field)
				anyFields = append(anyFields, e.Field)
			}
		}
		if len(fields) == 0 {
			return nil
		}
		switch typ {
		case "hash":
			pipe.HDel(ctx, key, fields...)
		case "set":
			pipe.SRem(ctx, key, anyFields...)
		case "zset":
			pipe.ZRem(ctx, key, anyFields...)
		default:
			return fmt.Errorf("redis: key is %s, not a collection", typ)
		}
	case engine.KeyStreamAdd:
		if typ != "stream" {
			return fmt.Errorf("redis: key is %s, not stream", typ)
		}
		values := make([]any, 0, len(edit.Entries)*2)
		for _, e := range edit.Entries {
			if e.Field == "" {
				continue
			}
			values = append(values, e.Field, e.Value)
		}
		if len(values) == 0 {
			return errors.New("redis: stream entry needs at least one field")
		}
		id := edit.ID
		if id == "" {
			id = "*"
		}
		pipe.XAdd(ctx, &redis.XAddArgs{Stream: key, ID: id, Values: values})
	case engine.KeyStreamDelete:
		if typ != "stream" {
			return fmt.Errorf("redis: key is %s, not stream", typ)
		}
		ids := make([]string, 0, len(edit.IDs))
		for _, id := range edit.IDs {
			if id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			pipe.XDel(ctx, key, ids...)
		}
	case engine.KeyExpire:
		if edit.TTL > 0 {
			pipe.PExpire(ctx, key, edit.TTL)
		} else {
			pipe.Persist(ctx, key)
		}
	case engine.KeyListSet:
		if typ != "list" {
			return fmt.Errorf("redis: key is %s, not list", typ)
		}
		for _, e := range edit.Entries {
			pipe.LSet(ctx, key, e.Index, e.Value)
		}
	case engine.KeyListDelete:
		if typ != "list" {
			return fmt.Errorf("redis: key is %s, not list", typ)
		}
		if len(edit.Entries) == 0 {
			return nil
		}
		sentinel, err := listSentinel("del")
		if err != nil {
			return err
		}
		pipe.Eval(ctx, listDeleteScript, []string{key}, edit.Entries[0].Index, sentinel)
	case engine.KeyListInsert:
		if typ != "list" {
			return fmt.Errorf("redis: key is %s, not list", typ)
		}
		if len(edit.Entries) == 0 {
			return nil
		}
		sentinel, err := listSentinel("ins")
		if err != nil {
			return err
		}
		dir := "BEFORE"
		if edit.After {
			dir = "AFTER"
		}
		pipe.Eval(ctx, listInsertScript, []string{key}, edit.Entries[0].Index, sentinel, dir, edit.Entries[0].Value)
	case engine.KeyListApply:
		if typ != "list" {
			return fmt.Errorf("redis: key is %s, not list", typ)
		}
		// 顺序固定：先按原始索引 LSET，再从大到小删除，最后从大到小插入。
		for _, s := range edit.Sets {
			pipe.LSet(ctx, key, s.Index, s.Value)
		}
		deletes := append([]int64(nil), edit.Deletes...)
		if len(deletes) > 0 {
			sentinel, err := listSentinel("del")
			if err != nil {
				return err
			}
			sort.Slice(deletes, func(i, j int) bool { return deletes[i] > deletes[j] })
			for _, index := range deletes {
				pipe.Eval(ctx, listDeleteScript, []string{key}, index, sentinel)
			}
		}
		if len(edit.Inserts) == 0 {
			break
		}
		inserts := append([]engine.ListInsertion(nil), edit.Inserts...)
		sort.SliceStable(inserts, func(i, j int) bool {
			if inserts[i].Index != inserts[j].Index {
				return inserts[i].Index > inserts[j].Index
			}
			return inserts[i].After && !inserts[j].After
		})
		for i := 0; i < len(inserts); {
			j := i
			for j < len(inserts) && inserts[j].Index == inserts[i].Index {
				j++
			}
			cur := inserts[i].Index - deletedBefore(edit.Deletes, inserts[i].Index)
			var afters, befores []engine.ListInsertion
			for _, in := range inserts[i:j] {
				if in.After {
					afters = append(afters, in)
				} else {
					befores = append(befores, in)
				}
			}
			// 同一位置的插入要逆序执行：LINSERT 每次紧贴 pivot，正序会得到反向结果。
			for k := len(afters) - 1; k >= 0; k-- {
				sentinel, err := listSentinel("ins")
				if err != nil {
					return err
				}
				pipe.Eval(ctx, listInsertScript, []string{key}, cur, sentinel, "AFTER", afters[k].Value)
			}
			// 前插每次紧贴 pivot 插入，按用户顺序执行即可；后插要逆序。
			for _, in := range befores {
				sentinel, err := listSentinel("ins")
				if err != nil {
					return err
				}
				pipe.Eval(ctx, listInsertScript, []string{key}, cur, sentinel, "BEFORE", in.Value)
				cur++ // 前插后 pivot 后移一位
			}
			i = j
		}
	case engine.KeyListPush:
		if typ != "list" {
			return fmt.Errorf("redis: key is %s, not list", typ)
		}
		values := make([]any, 0, len(edit.Entries))
		for _, e := range edit.Entries {
			values = append(values, e.Value)
		}
		if len(values) == 0 {
			return nil
		}
		if edit.Left {
			pipe.LPush(ctx, key, values...)
		} else {
			pipe.RPush(ctx, key, values...)
		}
	default:
		return errors.New("redis: unknown key edit operation")
	}
	return nil
}

func (s *session) DeleteKey(ctx context.Context, database, key, expect string, force bool) error {
	client, _, err := s.dbClient(database)
	if err != nil {
		return err
	}
	return client.Watch(ctx, func(tx *redis.Tx) error {
		if !force {
			fp, err := keyFingerprint(ctx, tx, key)
			if err != nil {
				return err
			}
			if fp != expect {
				return engine.ErrKeyChanged
			}
		}
		return tx.Del(ctx, key).Err()
	}, key)
}

func (s *session) RenameKey(ctx context.Context, database, key, newKey, expect string, force bool) error {
	client, _, err := s.dbClient(database)
	if err != nil {
		return err
	}
	return client.Watch(ctx, func(tx *redis.Tx) error {
		if !force {
			fp, err := keyFingerprint(ctx, tx, key)
			if err != nil {
				return err
			}
			if fp != expect {
				return engine.ErrKeyChanged
			}
		}
		return tx.Rename(ctx, key, newKey).Err()
	}, key)
}

// CreateKey 原子地新建一个键；已存在返回 engine.ErrKeyExists。
func (s *session) CreateKey(ctx context.Context, database, key string, create engine.KeyCreate) error {
	client, _, err := s.dbClient(database)
	if err != nil {
		return err
	}
	const guard = `if redis.call('EXISTS', KEYS[1]) == 1 then return 0 end `
	var script string
	var args []any
	switch create.Type {
	case "string":
		script = guard + `redis.call('SET', KEYS[1], ARGV[1]); return 1`
		args = []any{create.Value}
	case "hash":
		script = guard + `redis.call('HSET', KEYS[1], ARGV[1], ARGV[2]); return 1`
		args = []any{create.Field, create.Value}
	case "list":
		script = guard + `redis.call('RPUSH', KEYS[1], ARGV[1]); return 1`
		args = []any{create.Value}
	case "set":
		script = guard + `redis.call('SADD', KEYS[1], ARGV[1]); return 1`
		args = []any{create.Value}
	case "zset":
		script = guard + `redis.call('ZADD', KEYS[1], ARGV[1], ARGV[2]); return 1`
		args = []any{strconv.FormatFloat(create.Score, 'g', -1, 64), create.Field}
	case "stream":
		script = guard + `redis.call('XADD', KEYS[1], '*', ARGV[1], ARGV[2]); return 1`
		args = []any{create.Field, create.Value}
	default:
		return fmt.Errorf("redis: cannot create key of type %q", create.Type)
	}
	n, err := client.Eval(ctx, script, []string{key}, args...).Int()
	if err != nil {
		return err
	}
	if n == 0 {
		return engine.ErrKeyExists
	}
	return nil
}
