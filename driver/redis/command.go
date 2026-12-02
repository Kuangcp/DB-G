package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"db-g/engine"
)

// RunStatement 把一行 redis-cli 风格命令交给 Redis；空行/注释已在控制台侧过滤。
func (s *session) RunStatement(ctx context.Context, text string) (*engine.QueryResult, error) {
	argv, err := parseCommandLine(text)
	if err != nil {
		return nil, err
	}
	return s.RunCommand(ctx, argv)
}

// RunCommand 执行已拆好的 argv；同一 Session 上的调用串行化。
func (s *session) RunCommand(ctx context.Context, argv []string) (*engine.QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runLocked(ctx, argv)
}

func (s *session) runLocked(ctx context.Context, argv []string) (*engine.QueryResult, error) {
	if len(argv) == 0 {
		return nil, engine.NewUserError(engine.ErrCommandSyntax, "empty command")
	}
	name := strings.ToUpper(argv[0])
	switch name {
	case "WATCH":
		return nil, errors.New("ERR WATCH is not supported in the command console; use MULTI/EXEC without WATCH")
	case "MULTI":
		if s.inTx {
			return nil, errors.New("ERR MULTI calls can not be nested")
		}
		s.inTx, s.tx = true, nil
		return scalarResult("OK", 0), nil
	case "DISCARD":
		if !s.inTx {
			return nil, errors.New("ERR DISCARD without MULTI")
		}
		s.inTx, s.tx = false, nil
		return scalarResult("OK", 0), nil
	case "EXEC":
		if !s.inTx {
			return nil, errors.New("ERR EXEC without MULTI")
		}
		queued := s.tx
		s.inTx, s.tx = false, nil
		return s.execQueued(ctx, queued)
	}
	if s.inTx {
		s.tx = append(s.tx, append([]string(nil), argv...))
		return scalarResult("QUEUED", 0), nil
	}
	start := time.Now()
	cmd := s.clientLocked(s.active).Do(ctx, stringArgs(argv)...)
	dur := time.Since(start)
	if err := cmd.Err(); err != nil {
		if errors.Is(err, redis.Nil) {
			return resultForReply(argv, nil, dur), nil
		}
		return nil, err
	}
	return resultForReply(argv, cmd.Val(), dur), nil
}

func (s *session) execQueued(ctx context.Context, queued [][]string) (*engine.QueryResult, error) {
	client := s.clientLocked(s.active)
	start := time.Now()
	cmds, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, q := range queued {
			pipe.Do(ctx, stringArgs(q)...)
		}
		return nil
	})
	dur := time.Since(start)
	if err != nil {
		return nil, err
	}
	out := &engine.QueryResult{
		Columns:      []string{"#", "command", "result"},
		IsQuery:      true,
		ExecDuration: dur,
	}
	for i, cmd := range cmds {
		command := ""
		if i < len(queued) {
			command = strings.Join(queued[i], " ")
		}
		var result any
		if err := cmd.Err(); err != nil {
			result = "(error) " + err.Error()
		} else {
			result = cell(cmderValue(cmd))
		}
		out.Rows = append(out.Rows, []any{int64(i + 1), command, result})
	}
	return out, nil
}

func stringArgs(argv []string) []any {
	out := make([]any, len(argv))
	for i, s := range argv {
		out[i] = s
	}
	return out
}

func cmderValue(cmd redis.Cmder) any {
	if c, ok := cmd.(*redis.Cmd); ok {
		return c.Val()
	}
	return nil
}

// parseCommandLine 解析 redis-cli 风格的引号/反斜杠转义；支持 \xNN 与续行。
func parseCommandLine(text string) ([]string, error) {
	var (
		args     []string
		cur      strings.Builder
		inSingle bool
		inDouble bool
		escaped  bool
		hasToken bool
	)
	flush := func() {
		if hasToken {
			args = append(args, cur.String())
			cur.Reset()
			hasToken = false
		}
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if escaped {
			escaped = false
			switch c {
			case 'n':
				cur.WriteByte('\n')
				hasToken = true
			case 'r':
				cur.WriteByte('\r')
				hasToken = true
			case 't':
				cur.WriteByte('\t')
				hasToken = true
			case 'b':
				cur.WriteByte('\b')
				hasToken = true
			case 'a':
				cur.WriteByte('\a')
				hasToken = true
			case '\n':
				// 续行：反斜杠与换行都不进参数。
			case 'x':
				if i+2 >= len(text) {
					return nil, engine.NewUserError(engine.ErrCommandSyntax, "incomplete \\x escape")
				}
				n, err := strconv.ParseUint(text[i+1:i+3], 16, 8)
				if err != nil {
					return nil, engine.NewUserError(engine.ErrCommandSyntax, "invalid \\x escape")
				}
				cur.WriteByte(byte(n))
				hasToken = true
				i += 2
			default:
				cur.WriteByte(c)
				hasToken = true
			}
			continue
		}
		switch {
		case c == '\\':
			escaped = true
		case inSingle:
			if c == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(c)
			}
			hasToken = true
		case inDouble:
			if c == '"' {
				inDouble = false
			} else {
				cur.WriteByte(c)
			}
			hasToken = true
		case c == '\'':
			inSingle, hasToken = true, true
		case c == '"':
			inDouble, hasToken = true, true
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			flush()
		default:
			cur.WriteByte(c)
			hasToken = true
		}
	}
	if escaped {
		cur.WriteByte('\\')
		hasToken = true
	}
	if inSingle || inDouble {
		return nil, engine.NewUserError(engine.ErrCommandSyntax, "unterminated quote")
	}
	flush()
	if len(args) == 0 {
		return nil, engine.NewUserError(engine.ErrCommandSyntax, "empty command")
	}
	return args, nil
}

func scalarResult(v any, dur time.Duration) *engine.QueryResult {
	return &engine.QueryResult{
		Columns: []string{"value"}, Rows: [][]any{{v}}, IsQuery: true, ExecDuration: dur,
	}
}

// resultForReply 把 go-redis 的通用回复映射成结果网格。
func resultForReply(argv []string, v any, dur time.Duration) *engine.QueryResult {
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	out := &engine.QueryResult{IsQuery: true, ExecDuration: dur}
	name := strings.ToUpper(argv[0])
	sub := ""
	if len(argv) > 1 {
		sub = strings.ToUpper(argv[1])
	}
	if (name == "HGETALL" || (name == "CONFIG" && sub == "GET")) && isSlice(v) {
		items, _ := anySlice(v)
		out.Columns = []string{"field", "value"}
		for i := 0; i+1 < len(items); i += 2 {
			out.Rows = append(out.Rows, []any{cell(items[i]), cell(items[i+1])})
		}
		return out
	}
	switch x := v.(type) {
	case nil:
		out.Columns = []string{"value"}
		out.Rows = [][]any{{nil}}
	case map[any]any:
		out.Columns = []string{"field", "value"}
		out.Rows = mapRows(x)
		return out
	}
	if isMap(v) {
		out.Columns = []string{"field", "value"}
		out.Rows = mapRowsReflect(v)
		return out
	}
	if isSlice(v) {
		items, _ := anySlice(v)
		if len(items) > 0 && allRows(items) {
			cols := lenRow(items[0])
			out.Columns = make([]string, cols)
			for i := range out.Columns {
				out.Columns[i] = "c" + strconv.Itoa(i+1)
			}
			for _, item := range items {
				cells, _ := anySlice(item)
				row := make([]any, cols)
				for i := range row {
					row[i] = cell(cells[i])
				}
				out.Rows = append(out.Rows, row)
			}
			return out
		}
		out.Columns = []string{"value"}
		for _, item := range items {
			out.Rows = append(out.Rows, []any{cell(item)})
		}
		return out
	}
	out.Columns = []string{"value"}
	out.Rows = [][]any{{cell(v)}}
	return out
}

func cell(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(x)
	}
	if isMap(v) || isSlice(v) {
		return replyText(v)
	}
	return v
}

func replyText(v any) string {
	switch x := v.(type) {
	case nil:
		return "(nil)"
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	if isMap(v) || isSlice(v) {
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return fmt.Sprint(v)
}

func isSlice(v any) bool {
	if v == nil {
		return false
	}
	k := reflect.TypeOf(v).Kind()
	return k == reflect.Slice || k == reflect.Array
}

func isMap(v any) bool {
	if v == nil {
		return false
	}
	return reflect.TypeOf(v).Kind() == reflect.Map
}

func anySlice(v any) ([]any, bool) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

func allRows(items []any) bool {
	if len(items) == 0 {
		return false
	}
	n := lenRow(items[0])
	if n == 0 {
		return false
	}
	for _, item := range items {
		if !isSlice(item) || lenRow(item) != n {
			return false
		}
	}
	return true
}

func lenRow(v any) int {
	if !isSlice(v) {
		return 0
	}
	return reflect.ValueOf(v).Len()
}

func mapRows(m map[any]any) [][]any {
	keys := make([]string, 0, len(m))
	vals := make(map[string]any, len(m))
	for k, v := range m {
		ks := fmt.Sprint(k)
		keys = append(keys, ks)
		vals[ks] = v
	}
	sort.Strings(keys)
	rows := make([][]any, 0, len(keys))
	for _, k := range keys {
		rows = append(rows, []any{k, cell(vals[k])})
	}
	return rows
}

func mapRowsReflect(v any) [][]any {
	rv := reflect.ValueOf(v)
	keys := rv.MapKeys()
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i].Interface()) < fmt.Sprint(keys[j].Interface()) })
	rows := make([][]any, 0, len(keys))
	for _, k := range keys {
		rows = append(rows, []any{fmt.Sprint(k.Interface()), cell(rv.MapIndex(k).Interface())})
	}
	return rows
}

// CheckCommand 对高危命令做确定性检查；只返回规则，文案由 UI 本地化。
func (s *session) CheckCommand(ctx context.Context, command string) *engine.CommandRisk {
	argv, err := parseCommandLine(command)
	if err != nil || len(argv) == 0 {
		return nil
	}
	name := strings.ToUpper(argv[0])
	sub := ""
	if len(argv) > 1 {
		sub = strings.ToUpper(argv[1])
	}
	rule := ""
	switch name {
	case "FLUSHALL", "FLUSHDB":
		rule = "flush"
	case "SHUTDOWN":
		rule = "shutdown"
	case "DEBUG":
		rule = "debug"
	case "KEYS":
		rule = "keys"
	case "CONFIG":
		if sub == "SET" || sub == "RESETSTAT" || sub == "REWRITE" {
			rule = "config-write"
		}
	case "ACL":
		if sub == "SETUSER" || sub == "DELUSER" || sub == "LOAD" {
			rule = "acl-write"
		}
	case "SCRIPT":
		if sub == "FLUSH" {
			rule = "script-flush"
		}
	case "EVAL", "EVALSHA", "EVAL_RO", "EVALSHA_RO", "FCALL", "FCALL_RO":
		rule = "eval"
	case "CLUSTER":
		if sub == "RESET" || sub == "FAILOVER" || sub == "SET-CONFIG-EPOCH" || sub == "FORGET" {
			rule = "cluster-admin"
		}
	}
	if rule == "" {
		return nil
	}
	return &engine.CommandRisk{Rule: rule, Arg: name}
}

func (s *session) Commands(ctx context.Context) []engine.CommandSpec { return commandCatalog() }

var commandNames = []string{
	"APPEND", "AUTH", "BGREWRITEAOF", "BGSAVE", "BITCOUNT", "BITFIELD", "BITOP",
	"BLPOP", "BRPOP", "DBSIZE", "DECR", "DECRBY", "DEL", "DUMP", "ECHO", "EXISTS",
	"EXPIRE", "EXPIREAT", "EXPIRETIME", "EXEC", "GET", "GETDEL", "GETEX", "GETRANGE",
	"GETSET", "HDEL", "HEXISTS", "HGET", "HGETALL", "HINCRBY", "HKEYS", "HLEN",
	"HMGET", "HMSET", "HRANDFIELD", "HSCAN", "HSET", "HSETNX", "HSTRLEN", "HVALS",
	"INCR", "INCRBY", "INFO", "KEYS", "LASTSAVE", "LINDEX", "LINSERT", "LLEN",
	"LMOVE", "LPOP", "LPOS", "LPUSH", "LPUSHX", "LRANGE", "LREM", "LSET", "LTRIM",
	"MGET", "MOVE", "MSET", "MSETNX", "MULTI", "PERSIST", "PEXPIRE", "PEXPIREAT",
	"PFADD", "PFCOUNT", "PFMERGE", "PING", "PSETEX", "PUBLISH", "QUIT", "RANDOMKEY",
	"RENAME", "RENAMENX", "RESTORE", "RPOP", "RPOPLPUSH", "RPUSH", "RPUSHX",
	"SADD", "SCAN", "SCARD", "SDIFF", "SDIFFSTORE", "SELECT", "SET", "SETEX",
	"SETNX", "SETRANGE", "SINTER", "SINTERSTORE", "SISMEMBER", "SMEMBERS",
	"SMISMEMBER", "SMOVE", "SORT", "SPOP", "SRANDMEMBER", "SREM", "SSCAN",
	"STRLEN", "SUNION", "SUNIONSTORE", "SWAPDB", "TIME", "TTL", "TYPE", "UNLINK",
	"WAIT", "XACK", "XADD", "XAUTOCLAIM", "XCLAIM", "XDEL", "XLEN", "XPENDING",
	"XRANGE", "XREAD", "XREVRANGE", "XTRIM", "ZADD", "ZCARD", "ZCOUNT", "ZDIFF",
	"ZINCRBY", "ZINTER", "ZLEXCOUNT", "ZMSCORE", "ZPOPMAX", "ZPOPMIN",
	"ZRANDMEMBER", "ZRANGE", "ZRANGEBYLEX", "ZRANGEBYSCORE", "ZRANK", "ZREM",
	"ZREMRANGEBYLEX", "ZREMRANGEBYRANK", "ZREMRANGEBYSCORE", "ZREVRANGE",
	"ZREVRANK", "ZSCAN", "ZSCORE", "ZUNION",
}

func commandCatalog() []engine.CommandSpec {
	out := make([]engine.CommandSpec, 0, len(commandNames)+6)
	for _, name := range commandNames {
		out = append(out, engine.CommandSpec{Name: name})
	}
	out = append(out,
		engine.CommandSpec{Name: "CLIENT", Subcommands: []engine.CommandSpec{
			{Name: "GETNAME"}, {Name: "ID"}, {Name: "INFO"}, {Name: "KILL"}, {Name: "LIST"}, {Name: "SETNAME"},
		}},
		engine.CommandSpec{Name: "CLUSTER", Subcommands: []engine.CommandSpec{
			{Name: "INFO"}, {Name: "NODES"}, {Name: "SLOTS"}, {Name: "SHARDS"}, {Name: "FAILOVER"}, {Name: "RESET"},
		}},
		engine.CommandSpec{Name: "COMMAND", Subcommands: []engine.CommandSpec{
			{Name: "COUNT"}, {Name: "DOCS"}, {Name: "INFO"}, {Name: "LIST"},
		}},
		engine.CommandSpec{Name: "CONFIG", Subcommands: []engine.CommandSpec{
			{Name: "GET"}, {Name: "SET"}, {Name: "RESETSTAT"}, {Name: "REWRITE"},
		}},
		engine.CommandSpec{Name: "MEMORY", Subcommands: []engine.CommandSpec{
			{Name: "DOCTOR"}, {Name: "STATS"}, {Name: "USAGE"},
		}},
		engine.CommandSpec{Name: "SCRIPT", Subcommands: []engine.CommandSpec{
			{Name: "EXISTS"}, {Name: "FLUSH"}, {Name: "LOAD"},
		}},
		engine.CommandSpec{Name: "XGROUP", Subcommands: []engine.CommandSpec{
			{Name: "CREATE"}, {Name: "CREATECONSUMER"}, {Name: "DELCONSUMER"}, {Name: "DESTROY"}, {Name: "SETID"},
		}},
		engine.CommandSpec{Name: "XINFO", Subcommands: []engine.CommandSpec{
			{Name: "CONSUMERS"}, {Name: "GROUPS"}, {Name: "STREAM"},
		}},
	)
	return out
}
