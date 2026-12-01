package shardmaster

//
// Shardmaster 的 clerk。
// 请不要修改这个文件。
//

import "net/rpc"
import "time"
import "fmt"

type Clerk struct {
	servers []string // shardmaster 副本
}

func MakeClerk(servers []string) *Clerk {
	ck := new(Clerk)
	ck.servers = servers
	return ck
}

//
// call() 向服务器 srv 上名为 rpcname 的处理器
// 发送参数为 args 的 RPC，等待应答，
// 并把应答保存在 reply 中。reply 参数
// 应该是一个指向 reply 结构的指针。
//
// 如果服务器作出了应答，返回值为 true；
// 如果 call() 无法联系到服务器，则为 false。特别是，
// 只有当 call() 返回 true 时，reply 的内容才是有效的。
//
// 你应该假设：如果服务器已经死掉，call() 过一会儿
// 会返回一个错误。
// 不要自己提供超时机制。
//
// 在 client.go 和 server.go 中，请使用 call() 发送所有 RPC。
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

func (ck *Clerk) Query(num int) Config {
	for {
		// 尝试每个已知的服务器。
		for _, srv := range ck.servers {
			args := &QueryArgs{}
			args.Num = num
			var reply QueryReply
			ok := call(srv, "ShardMaster.Query", args, &reply)
			if ok {
				return reply.Config
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (ck *Clerk) Join(gid int64, servers []string) {
	for {
		// 尝试每个已知的服务器。
		for _, srv := range ck.servers {
			args := &JoinArgs{}
			args.GID = gid
			args.Servers = servers
			var reply JoinReply
			ok := call(srv, "ShardMaster.Join", args, &reply)
			if ok {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (ck *Clerk) Leave(gid int64) {
	for {
		// 尝试每个已知的服务器。
		for _, srv := range ck.servers {
			args := &LeaveArgs{}
			args.GID = gid
			var reply LeaveReply
			ok := call(srv, "ShardMaster.Leave", args, &reply)
			if ok {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (ck *Clerk) Move(shard int, gid int64) {
	for {
		// 尝试每个已知的服务器。
		for _, srv := range ck.servers {
			args := &MoveArgs{}
			args.Shard = shard
			args.GID = gid
			var reply MoveReply
			ok := call(srv, "ShardMaster.Move", args, &reply)
			if ok {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}
