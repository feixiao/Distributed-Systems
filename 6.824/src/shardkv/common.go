package shardkv

//
// 分片 key/value 服务器。
// 许多复制组，每个组运行 op-at-a-time paxos。
// Shardmaster 决定哪个组负责哪个 shard。
// Shardmaster 会不时改变 shard 的分配。
//
// 你必须修改这些定义。
//

const (
	OK            = "OK"
	ErrNoKey      = "ErrNoKey"
	ErrWrongGroup = "ErrWrongGroup"
)

type Err string

// Put 或 Append
type PutAppendArgs struct {
	// 你要在这里添加定义。
	Key   string
	Value string
	Op    string // "Put" 或 "Append"
	// 你要在这里添加定义。
	// 字段名必须以大写字母开头，
	// 否则 RPC 会出错。
}

type PutAppendReply struct {
	WrongLeader bool
	Err         Err
}

type GetArgs struct {
	Key string
	// 你要在这里添加定义。
}

type GetReply struct {
	WrongLeader bool
	Err         Err
	Value       string
}
