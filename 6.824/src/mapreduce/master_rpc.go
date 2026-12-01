package mapreduce

import (
	"fmt"
	"log"
	"net"
	"net/rpc"
	"os"
)

// Shutdown是一个关闭Master RPC服务器的RPC方法。
// shotdown是一个RPC方法，用于关闭master rpc服务器。
func (mr *Master) Shutdown(_, _ *struct{}) error {
	debug("Shutdown: registration server\n")
	close(mr.shutdown)
	mr.l.Close() // 使Accept失败
	return nil
}

// startRPCServer启动Master的RPC服务器。只要worker还活着,它就
// 继续接受RPC调用(特别是Register)。
// startServer是开启master rpc服务。不断的接受来自worker的rpc调用。
func (mr *Master) startRPCServer() {
	rpcs := rpc.NewServer()
	rpcs.Register(mr) // 注册自己的方法
	os.Remove(mr.address) // 只对"unix"需要
	l, e := net.Listen("unix", mr.address)  // unix套接字，套接字和文件绑定
	if e != nil {
		log.Fatal("RegstrationServer", mr.address, " error: ", e)
	}
	mr.l = l

	// 现在既然我们正在监听master地址,就可以
	// 把接受连接这件事派发到另一个线程中。
	go func() {
	loop:
		for {
			select {
			case <-mr.shutdown: // close的时候退出
				break loop
			default:
			}
			conn, err := mr.l.Accept()
			if err == nil {
				go func() {
					rpcs.ServeConn(conn)
					conn.Close()
				}()
			} else {
				debug("RegistrationServer: accept error", err)
				break
			}
		}
		debug("RegistrationServer: done\n")
	}()
}

// stopRPCServer停止master RPC服务器。
// 这必须通过一个RPC来完成,以避免RPC
// 服务器线程和当前线程之间的竞态条件。
// 关闭rpc 服务的方法。
func (mr *Master) stopRPCServer() {
	var reply ShutdownReply
	ok := call(mr.address, "Master.Shutdown", new(struct{}), &reply)
	if ok == false {
		fmt.Printf("Cleanup: RPC %s error\n", mr.address)
	}
	debug("cleanupRegistration: done\n")
}
