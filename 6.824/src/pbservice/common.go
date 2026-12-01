package pbservice

const (
	OK             = "OK"
	ErrNoKey       = "ErrNoKey"
	ErrWrongServer = "ErrWrongServer"
)

type Err string

// Put 或 Append
type PutAppendArgs struct {
	Key   string
	Value string
	// 你要在这里添加定义。

	// 字段名必须以大写字母开头，
	// 否则 RPC 会出错。
}

type PutAppendReply struct {
	Err Err
}

type GetArgs struct {
	Key string
	// 你要在这里添加定义。
}

type GetReply struct {
	Err   Err
	Value string
}


// 你的 RPC 定义放这里。
