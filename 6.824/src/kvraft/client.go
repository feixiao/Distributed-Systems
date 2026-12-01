package raftkv

import "labrpc"
import "crypto/rand"
import "math/big"


type Clerk struct {
	servers []*labrpc.ClientEnd
	// 你必须修改这个结构体。
}

func nrand() int64 {
	max := big.NewInt(int64(1) << 62)
	bigx, _ := rand.Int(rand.Reader, max)
	x := bigx.Int64()
	return x
}

func MakeClerk(servers []*labrpc.ClientEnd) *Clerk {
	ck := new(Clerk)
	ck.servers = servers
	// 你必须在这里添加代码。
	return ck
}

//
// 获取某个 key 的当前值。
// 如果 key 不存在，返回 ""。
// 面对其他一切错误，都一直重试下去。
//
// 你可以用如下代码发送 RPC：
// ok := ck.servers[i].Call("RaftKV.Get", &args, &reply) // 发送一个 Get RPC
//
// args 和 reply 的类型（包括是否为指针）
// 必须与 RPC handler 函数声明的参数类型一致，
// 并且 reply 必须以指针形式传入。
//
func (ck *Clerk) Get(key string) string {

	// 你必须修改这个函数。
	return ""
}

//
// 供 Put 和 Append 共用。
//
// 你可以用如下代码发送 RPC：
// ok := ck.servers[i].Call("RaftKV.PutAppend", &args, &reply) // 发送一个 PutAppend RPC
//
// args 和 reply 的类型（包括是否为指针）
// 必须与 RPC handler 函数声明的参数类型一致，
// 并且 reply 必须以指针形式传入。
//
func (ck *Clerk) PutAppend(key string, value string, op string) {
	// 你必须修改这个函数。
}

func (ck *Clerk) Put(key string, value string) {
	ck.PutAppend(key, value, "Put")
}
func (ck *Clerk) Append(key string, value string) {
	ck.PutAppend(key, value, "Append")
}
