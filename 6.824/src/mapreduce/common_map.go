package mapreduce

import (
	"hash/fnv"
	"io/ioutil"
	"os"
	"encoding/json"
	"fmt"
)

// doMap完成一个map worker的工作:它读取一个输入文件
// (inFile),对该文件的内容调用用户定义的map函数(mapF),
// 并把输出切分到nReduce个中间文件中。
// doMap的工作内容如下：读取输入文件（inFile）, 调用用户自己定义的map函数mapF处理文件内容，
// 分割输出到nReduce份中间文件。
func doMap(
	jobName string, // 这个MapReduce作业的名字
	mapTaskNumber int, // 这是第几个map任务
	inFile string,
	nReduce int, // 将要运行的reduce任务的数量(论文中的"R")
	mapF func(file string, contents string) []KeyValue,
) {
	// TODO:
	// 你需要编写这个函数。
	// 你可以使用reduceName(jobName, mapTaskNumber, r)找到这个map任务
	// 给编号为r的reduce任务输出的文件名。下面doMap之后给出的
	// ihash函数应该用来决定某个key属于哪个文件。
	//
	// map任务的中间输出以多个文件的形式保存在文件系统中,它们的
	// 文件名表明是哪个map任务产生了它们,以及它们是给哪个reduce任务的。
	// 想出一个在磁盘上存储键/值对的方案可能会比较棘手,
	// 特别是考虑到key和value都
	// 可能包含换行符、引号以及你能想到的任何其他字符。
	//
	// 一种经常被用来把数据序列化为字节流(另一端可以正确地
	// 从中重建数据)的格式是JSON。我们不要求你
	// 使用JSON,但既然reduce任务的输出*必须*是JSON,
	// 在这里熟悉它对你是有用的。你可以使用下面的
	// 注释代码把一个数据结构以JSON字符串的形式写入文件。
	// 对应的解码函数可以在
	// common_reduce.go中找到。
	//
	//   enc := json.NewEncoder(file)
	//   for _, kv := ... {
	//     err := enc.Encode(&kv)
	//
	// 记住在你写完所有的值之后要关闭文件!

	// 你需要重写这个函数。你可以通过reduceName获取文件名,使用map任务的输入为reduce任务提供输出。
	// 下面给出的ihash函数应该被用于决定每个key属于的文件。
	//
	// map任务的中间输入以多文件的形式保存在文件系统上,它们的文件名说明是哪个map任务产生的,同时也说明哪个reduce任务会处理它们。
	// 想出如何存储键/值对在磁盘上的方案可能会非常棘手,特别地, 当我们考虑到key和value都包含新行(newlines),引用(quotes),或者其他
	// 你想到的字符。
	//
	// 有一种格式经常被用来序列化数据到字节流,然后可以通过字节流进行重建，这种格式是json。你没有被强制使用JSON,但是reduce任务的输出
	// 必须是JSON格式,熟悉JSON数据格式会对你有所帮助。你可以使用下面的代码将数据结构以JSON字符串的形式输出。对应的解码函数在common_reduce.go
	// 可以找到。
	//
	//   enc := json.NewEncoder(file)
	//   for _, kv := ... {
	//     err := enc.Encode(&kv)
	//
	//   记得关闭文件当你写完全部的数据之后。


	// 注：Map的大致流程如下(官方教材建议不上传代码，所以去除)
	// 　S1: 　打开输入文件，并且读取全部数据
	//  S2： 调用用户自定义的mapF函数,分检数据,在word count的案例中分割成单词
	//  S3： 将mapF返回的数据根据key分类,跟文件名对应(reduceName获取文件名)
	// 　S4: 　将分类好的数据分别写入不同文件

}

func ihash(s string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return h.Sum32()
}
