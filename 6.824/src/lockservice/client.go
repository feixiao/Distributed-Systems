package lockservice

import "net/rpc"
import "fmt"


//
// lockservice 的 Clerk 位于客户端，
// 并维护少量的状态。
//
type Clerk struct {
	servers [2]string // 主服务器端口，备份服务器端口
	// 你的定义放在这里。
}


func MakeClerk(primary string, backup string) *Clerk {
	ck := new(Clerk)
	ck.servers[0] = primary
	ck.servers[1] = backup
	// 你的初始化代码放在这里。
	return ck
}

//
// call() 向服务器 srv 上名为 rpcname 的 handler
// 发送一个 RPC，参数为 args，等待回复，并把回复
// 保存在 reply 中。reply 参数应是
// 回复结构体的地址。
//
// 返回值：如果服务器有响应返回 true；
// 如果 call() 无法联系到服务器则返回 false。
// 特别是，当且仅当 call() 返回 true 时 reply 的内容才有效。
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
// 向锁服务申请一个锁。
// 如果锁服务授予了锁返回 true，
// 否则返回 false。
//
// 你将不得不修改这个函数。
//
func (ck *Clerk) Lock(lockname string) bool {
	// 准备参数。
	args := &LockArgs{}
	args.Lockname = lockname
	var reply LockReply

	// 发送 RPC 请求，等待回复。
	ok := call(ck.servers[0], "LockServer.Lock", args, &reply)
	if ok == false {
		return false
	}

	return reply.OK
}


//
// 请求锁服务释放一个锁。
// 如果该锁之前正被持有返回 true，
// 否则返回 false。
//

func (ck *Clerk) Unlock(lockname string) bool {

	// 你的代码放在这里。

	return false
}
