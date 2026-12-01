package viewservice

import "net/rpc"
import "fmt"

//
// viewservice 的 Clerk 位于客户端，
// 并维护一点状态。
//
type Clerk struct {
	me     string // 客户端的名字（host:port）
	server string // viewservice 的 host:port
}

func MakeClerk(me string, server string) *Clerk {
	ck := new(Clerk)
	ck.me = me
	ck.server = server
	return ck
}

//
// call() 向服务器 srv 上的 rpcname 处理器
// 发送一个带参数 args 的 RPC，等待应答，
// 并把应答放在 reply 中。reply 参数应该是
// 一个指向应答结构体的指针。
//
// 返回值在服务器有应答时为 true，
// call() 无法联系到服务器时为 false。特别是，
// 只有 call() 返回 true 时 reply 的内容才有效。
//
// 你应该假定，如果服务器已死，call() 过一会儿
// 会返回一个错误。
// 不要自己实现超时机制。
//
// 在 client.go 和 server.go 中，请用 call() 发送所有 RPC。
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

func (ck *Clerk) Ping(viewnum uint) (View, error) {
	// 准备参数。
	args := &PingArgs{}
	args.Me = ck.me
	args.Viewnum = viewnum
	var reply PingReply

	// 发送 RPC 请求，等待应答。
	ok := call(ck.server, "ViewServer.Ping", args, &reply)
	if ok == false {
		return View{}, fmt.Errorf("Ping(%v) failed", viewnum)
	}

	return reply.View, nil
}

func (ck *Clerk) Get() (View, bool) {
	args := &GetArgs{}
	var reply GetReply
	ok := call(ck.server, "ViewServer.Get", args, &reply)
	if ok == false {
		return View{}, false
	}
	return reply.View, true
}

func (ck *Clerk) Primary() string {
	v, ok := ck.Get()
	if ok {
		return v.Primary
	}
	return ""
}
