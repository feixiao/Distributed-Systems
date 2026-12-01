package shardmaster

//
// Shard 主服务器：把 shard 分配给各个复制组。
//
// RPC 接口：
// Join(servers) —— 添加一组组（gid 到服务器列表的映射）。
// Leave(gids) —— 删除一组组。
// Move(shard, gid) —— 把一个 shard 从当前属主移交给 gid。
// Query(num) —— 获取第 num 号 Config；如果 num==-1 则获取最新的配置。
//
// 一个 Config（配置）描述了一组复制组，以及负责每个
// shard 的复制组。Config 是带编号的。Config
// #0 是初始配置，没有任何组，所有 shard
// 都分配给组 0（非法组）。
//
// GID 是复制组的 ID。GID 必须唯一且 > 0。
// 一个 GID 加入后又离开，就不应再加入。
//
// 你需要给 RPC 参数添加字段。
//

// shard 的数量。
const NShards = 10

// 一个配置——shard 到组的分配。
// 请不要修改。
type Config struct {
	Num    int              // 配置编号
	Shards [NShards]int     // shard 对应的 gid
	Groups map[int][]string // gid 对应的 servers 列表
}

const (
	OK = "OK"
)

type Err string

type JoinArgs struct {
	Servers map[int][]string // 新的 GID -> servers 映射
}

type JoinReply struct {
	WrongLeader bool
	Err         Err
}

type LeaveArgs struct {
	GIDs []int
}

type LeaveReply struct {
	WrongLeader bool
	Err         Err
}

type MoveArgs struct {
	Shard int
	GID   int
}

type MoveReply struct {
	WrongLeader bool
	Err         Err
}

type QueryArgs struct {
	Num int // 期望的配置编号
}

type QueryReply struct {
	WrongLeader bool
	Err         Err
	Config      Config
}
