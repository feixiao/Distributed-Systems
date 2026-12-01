package shardkv

//
// 与分片 key/value 服务通信的客户端代码。
//
// 客户端先向 shardmaster 询问
// shard（key）到组的分配，然后
// 与持有该 key 所属 shard 的那个组通信。
//

import "labrpc"
import "crypto/rand"
import "math/big"
import "shardmaster"
import "time"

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

func nrand() int64 {
	max := big.NewInt(int64(1) << 62)
	bigx, _ := rand.Int(rand.Reader, max)
	x := bigx.Int64()
	return x
}

type Clerk struct {
	sm       *shardmaster.Clerk
	config   shardmaster.Config
	make_end func(string) *labrpc.ClientEnd
	// 你必须修改这个结构体。
}

//
// 测试器调用 MakeClerk。
//
// 调用 shardmaster.MakeClerk() 需要 masters[]。
//
// make_end(servername) 把 Config.Groups[gid][i]
// 中的服务器名字转换成一个可以
// 发送 RPC 的 labrpc.ClientEnd。
//
func MakeClerk(masters []*labrpc.ClientEnd, make_end func(string) *labrpc.ClientEnd) *Clerk {
	ck := new(Clerk)
	ck.sm = shardmaster.MakeClerk(masters)
	ck.make_end = make_end
	// 你要在这里添加代码。
	return ck
}

//
// 获取一个 key 的当前值。
// 如果 key 不存在则返回 ""。
// 面对其他一切错误都一直重试下去。
// 你必须修改这个函数。
//
func (ck *Clerk) Get(key string) string {
	args := GetArgs{}
	args.Key = key

	for {
		shard := key2shard(key)
		gid := ck.config.Shards[shard]
		if servers, ok := ck.config.Groups[gid]; ok {
			// 尝试该 shard 的每一个服务器。
			for si := 0; si < len(servers); si++ {
				srv := ck.make_end(servers[si])
				var reply GetReply
				ok := srv.Call("ShardKV.Get", &args, &reply)
				if ok && reply.WrongLeader == false && (reply.Err == OK || reply.Err == ErrNoKey) {
					return reply.Value
				}
				if ok && (reply.Err == ErrWrongGroup) {
					break
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
		// 向 master 询问最新的配置。
		ck.config = ck.sm.Query(-1)
	}

	return ""
}

//
// 由 Put 和 Append 共用。
// 你必须修改这个函数。
//
func (ck *Clerk) PutAppend(key string, value string, op string) {
	args := PutAppendArgs{}
	args.Key = key
	args.Value = value
	args.Op = op


	for {
		shard := key2shard(key)
		gid := ck.config.Shards[shard]
		if servers, ok := ck.config.Groups[gid]; ok {
			for si := 0; si < len(servers); si++ {
				srv := ck.make_end(servers[si])
				var reply PutAppendReply
				ok := srv.Call("ShardKV.PutAppend", &args, &reply)
				if ok && reply.WrongLeader == false && reply.Err == OK {
					return
				}
				if ok && reply.Err == ErrWrongGroup {
					break
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
		// 向 master 询问最新的配置。
		ck.config = ck.sm.Query(-1)
	}
}

func (ck *Clerk) Put(key string, value string) {
	ck.PutAppend(key, value, "Put")
}
func (ck *Clerk) Append(key string, value string) {
	ck.PutAppend(key, value, "Append")
}
