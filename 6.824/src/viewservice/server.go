package viewservice

import "net"
import "net/rpc"
import "log"
import "time"
import "sync"
import "fmt"
import "os"
import "sync/atomic"

type ViewServer struct {
	mu       sync.Mutex
	l        net.Listener
	dead     int32 // 用于测试
	rpccount int32 // 用于测试
	me       string


	// 你的声明放这里。
}

//
// 服务器 Ping RPC 处理器。
//
func (vs *ViewServer) Ping(args *PingArgs, reply *PingReply) error {

	// 你的代码放这里。

	return nil
}

//
// 服务器 Get() RPC 处理器。
//
func (vs *ViewServer) Get(args *GetArgs, reply *GetReply) error {

	// 你的代码放这里。

	return nil
}


//
// tick() 每 PingInterval 被调用一次；它应该
// 注意到哪些服务器死亡或恢复，并
// 相应地更改视图。
//
func (vs *ViewServer) tick() {

	// 你的代码放这里。
}

//
// 让服务器关闭自己。
// 用于测试。
// 请不要修改这两个函数。
//
func (vs *ViewServer) Kill() {
	atomic.StoreInt32(&vs.dead, 1)
	vs.l.Close()
}

//
// 该服务器是否被要求关闭？
//
func (vs *ViewServer) isdead() bool {
	return atomic.LoadInt32(&vs.dead) != 0
}

// 请不要修改这个函数。
func (vs *ViewServer) GetRPCCount() int32 {
	return atomic.LoadInt32(&vs.rpccount)
}

func StartServer(me string) *ViewServer {
	vs := new(ViewServer)
	vs.me = me
	// 你的 vs.* 初始化代码放这里。

	// 向 net/rpc 告知我们的 RPC 服务器和处理器。
	rpcs := rpc.NewServer()
	rpcs.Register(vs)

	// 准备接收来自客户端的连接。
	// 把 "unix" 改成 "tcp" 就可以通过网络使用。
	os.Remove(vs.me) // 只在 "unix" 时需要
	l, e := net.Listen("unix", vs.me)
	if e != nil {
		log.Fatal("listen error: ", e)
	}
	vs.l = l

	// 请不要修改下面的任何代码，
	// 也不要做任何篡改它的尝试。

	// 创建一个线程来接受来自客户端的 RPC 连接。
	go func() {
		for vs.isdead() == false {
			conn, err := vs.l.Accept()
			if err == nil && vs.isdead() == false {
				atomic.AddInt32(&vs.rpccount, 1)
				go rpcs.ServeConn(conn)
			} else if err == nil {
				conn.Close()
			}
			if err != nil && vs.isdead() == false {
				fmt.Printf("ViewServer(%v) accept: %v\n", me, err.Error())
				vs.Kill()
			}
		}
	}()

	// 创建一个线程来定期调用 tick()。
	go func() {
		for vs.isdead() == false {
			vs.tick()
			time.Sleep(PingInterval)
		}
	}()

	return vs
}
