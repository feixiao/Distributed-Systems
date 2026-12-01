package kvpaxos

import "net/rpc"
import "crypto/rand"
import "math/big"

import "fmt"

type Clerk struct {
	servers []string
	// 你必须修改这个结构体。
}

func nrand() int64 {
	max := big.NewInt(int64(1) << 62)
	bigx, _ := rand.Int(rand.Reader, max)
	x := bigx.Int64()
	return x
}

func MakeClerk(servers []string) *Clerk {
	ck := new(Clerk)
	ck.servers = servers
	// 你必须在这里添加代码。
	return ck
}

//
// call() 向服务器 srv 上名为 rpcname 的 handler
// 发送一个 RPC，参数为 args，等待回复，并把回复
// 保存在 reply 中。reply 参数应是
// 一个指向回复结构体的指针。
//
// 返回值：如果服务器有响应返回 true；
// 如果 call() 无法联系到服务器则返回 false。
// 特别是，只有当 call() 返回 true 时 reply 的内容才有效。
//
// 应假定如果服务器已宕机，
// call() 在等待一段时间后会返回一个错误。
// 不要自己实现超时机制。
//
// 在 client.go 和 server.go 中，请一律使用 call() 发送所有 RPC。
// 请不要修改这个函数。
//
func call(srv string, rpcname string,
	args interface{}, reply interface{}) bool {
	c, errx := rpc.Dial("unix", srv)
	if errx != nil {
		return false
	}
	defer c.Close()

	err := c.Call(rpcname, args, reply)
	if err == nil {
		return true
	}

	fmt.Println(err)
	return false
}

//
// 获取某个 key 的当前值。
// 如果 key 不存在，返回 ""。
// 面对其他一切错误，都一直重试下去。
//
func (ck *Clerk) Get(key string) string {
	// 你必须修改这个函数。
	return ""
}

//
// 供 Put 和 Append 共用。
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
