package lockservice

//
// 一个简单锁服务的 RPC 定义。
//
// 你将需要修改这个文件。
//

//
// Lock(lockname) 在锁未被持有时返回 OK=true。
// 如果它正被持有，则立即返回 OK=false。
//
type LockArgs struct {
	// Go 的 net/rpc 要求这些字段名
	// 必须以大写字母开头！
	Lockname string // 锁的名字
}

type LockReply struct {
	OK bool
}

//
// Unlock(lockname) 在锁正被持有时返回 OK=true。
// 如果锁未被持有，返回 OK=false。
//
type UnlockArgs struct {
	Lockname string
}

type UnlockReply struct {
	OK bool
}
