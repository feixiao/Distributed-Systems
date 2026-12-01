package shardmaster

//
// Shard 主服务器：把 shard 分配给各个复制组。
//
// RPC 接口：
// Join(gid, servers) -- 复制组 gid 加入，给它分配一些 shard。
// Leave(gid) -- 复制组 gid 退出，移交它所有的 shard。
// Move(shard, gid) -- 把一个 shard 从当前属主移交给 gid。
// Query(num) -> 获取第 num 号 Config；如果 num==-1 则获取最新的配置。
//
// 一个 Config（配置）描述了一组复制组，以及负责每个
// shard 的复制组。Config 是带编号的。Config
// #0 是初始配置，没有任何组，所有 shard
// 都分配给组 0（非法组）。
//
// GID 是复制组的 ID。GID 必须唯一且 > 0。
// 一个 GID 加入后又离开，就不应再加入。
//
// 请不要修改这个文件。
//

const NShards = 10

type Config struct {
	Num    int                // 配置编号
	Shards [NShards]int64     // shard 对应的 gid
	Groups map[int64][]string // gid 对应的 servers 列表
}

type JoinArgs struct {
	GID     int64    // 唯一的复制组 ID
	Servers []string // 组内服务器的端口
}

type JoinReply struct {
}

type LeaveArgs struct {
	GID int64
}

type LeaveReply struct {
}

type MoveArgs struct {
	Shard int
	GID   int64
}

type MoveReply struct {
}

type QueryArgs struct {
	Num int // 想要的配置编号
}

type QueryReply struct {
	Config Config
}
