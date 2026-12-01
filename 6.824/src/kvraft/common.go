package raftkv

const (
	OK       = "OK"
	ErrNoKey = "ErrNoKey"
)

type Err string

// Put 或 Append
type PutAppendArgs struct {
	// 你必须在这里添加定义。
	Key   string
	Value string
	Op    string // "Put" 或 "Append"
	// 你必须在这里添加定义。
	// 字段名必须以大写字母开头，
	// 否则 RPC 会出错。
}

type PutAppendReply struct {
	WrongLeader bool
	Err         Err
}

type GetArgs struct {
	Key string
	// 你必须在这里添加定义。
}

type GetReply struct {
	WrongLeader bool
	Err         Err
	Value       string
}
