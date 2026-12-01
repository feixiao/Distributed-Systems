package shardkv

import "shardmaster"
import "net/rpc"
import "time"
import "sync"
import "fmt"
import "crypto/rand"
import "math/big"

type Clerk struct {
	mu     sync.Mutex // 一次只发一个 RPC
	sm     *shardmaster.Clerk
	config shardmaster.Config
	// 你需要修改 Clerk。
}

func nrand() int64 {
	max := big.NewInt(int64(1) << 62)
	bigx, _ := rand.Int(rand.Reader, max)
	x := bigx.Int64()
	return x
}

func MakeClerk(shardmasters []string) *Clerk {
	ck := new(Clerk)
	ck.sm = shardmaster.MakeClerk(shardmasters)
	// 你需要修改 MakeClerk。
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

//
// 一个 key 属于哪个 shard？
// 请使用这个函数，
// 请不要修改它。
//
func key2shard(key string) int {
	shard := 0
	if len(key) > 0 {
		shard = int(key[0])
	}
	shard %= shardmaster.NShards
	return shard
}

//
// 获取一个 key 的当前值。
// 如果该 key 不存在，返回 ""。
// 面对所有其他错误，会永远重试。
//
func (ck *Clerk) Get(key string) string {
	ck.mu.Lock()
	defer ck.mu.Unlock()

	// 你需要修改 Get()。

	for {
		shard := key2shard(key)

		gid := ck.config.Shards[shard]

		servers, ok := ck.config.Groups[gid]

		if ok {
			// 尝试该 shard 复制组中的每个服务器。
			for _, srv := range servers {
				args := &GetArgs{}
				args.Key = key
				var reply GetReply
				ok := call(srv, "ShardKV.Get", args, &reply)
				if ok && (reply.Err == OK || reply.Err == ErrNoKey) {
					return reply.Value
				}
				if ok && (reply.Err == ErrWrongGroup) {
					break
				}
			}
		}

		time.Sleep(100 * time.Millisecond)

		// 向 master 询问新的配置。
		ck.config = ck.sm.Query(-1)
	}
}

// 发送一个 Put 或 Append 请求。
func (ck *Clerk) PutAppend(key string, value string, op string) {
	ck.mu.Lock()
	defer ck.mu.Unlock()

	// 你需要修改 PutAppend()。

	for {
		shard := key2shard(key)

		gid := ck.config.Shards[shard]

		servers, ok := ck.config.Groups[gid]

		if ok {
			// 尝试该 shard 复制组中的每个服务器。
			for _, srv := range servers {
				args := &PutAppendArgs{}
				args.Key = key
				args.Value = value
				args.Op = op
				var reply PutAppendReply
				ok := call(srv, "ShardKV.PutAppend", args, &reply)
				if ok && reply.Err == OK {
					return
				}
				if ok && (reply.Err == ErrWrongGroup) {
					break
				}
			}
		}

		time.Sleep(100 * time.Millisecond)

		// 向 master 询问新的配置。
		ck.config = ck.sm.Query(-1)
	}
}

func (ck *Clerk) Put(key string, value string) {
	ck.PutAppend(key, value, "Put")
}
func (ck *Clerk) Append(key string, value string) {
	ck.PutAppend(key, value, "Append")
}
