package mapreduce

import (
	"fmt"
	"os"
	"encoding/json"
	"io"
	"log"
)

// doReduce完成一个reduce worker的工作:它读取该任务的中间
// 键/值对(由map阶段产生),按key对中间键/值对排序,
// 对每个key调用用户定义的reduce函数(reduceF),
// 并把输出写到磁盘上。
func doReduce(
	jobName string, // 整个MapReduce作业的名字
	reduceTaskNumber int, // 这是第几个reduce任务
	nMap int, // 已经运行的map任务的数量(论文中的"M")
	reduceF func(key string, values []string) string,
) {
	// TODO:
	// 你需要编写这个函数。
	// 你可以使用reduceName(jobName, m, reduceTaskNumber)找到来自编号为m的
	// map任务的、属于这个reduce任务的中间文件。
	// 记住你已经把值编码进了中间文件,所以你需要
	// 解码它们。如果你选择使用JSON,你可以通过创建一个decoder,
	// 然后反复对它调用.Decode(),直到Decode()返回一个错误,
	// 从而读出多个解码后的值。
	//
	// 你应该把reduce后的输出作为JSON编码的KeyValue
	// 对象写到一个名为mergeName(jobName, reduceTaskNumber)的文件中。我们要求
	// 你在这里使用JSON,因为那是合并所有reduce任务
	// 输出的合并器所期望的。JSON没有什么"特别"之处
	// -- 它只是我们选择使用的序列化格式。它将
	// 大致像这样:
	//
	// enc := json.NewEncoder(mergeFile)
	// for key in ... {
	// 	enc.Encode(KeyValue{key, reduceF(...)})
	// }
	// file.Close()

	// 你需要完成这个函数。你可与获取到来自map任务生产的中间数据，通过reduceName获取到文件名。
	//  记住你应该编码了值到中间文件,所以你需要解码它们。如果你选择了使用JSON,你通过创建decoder读取到多个
	// 解码之后的值，直接调用Decode直到返回错误。
	//
	// 你应该将reduce输出以JSON编码的方式保存到文件，文件名通过mergeName获取。我们建议你在这里使用JSON,

	// key是中间文件里面键值，value是字符串,这个map用于存储相同键值元素的合并

	// Reduce的过程如下：
	//  S1: 获取到Map产生的文件并打开(reduceName获取文件名)
	// 　S2：获取中间文件的数据(对多个map产生的文件更加值合并)
	// 　S3：打开文件（mergeName获取文件名），将用于存储Reduce任务的结果
	// 　S4：合并结果之后(S2)，进行reduceF操作, work count的操作将结果累加，也就是word出现在这个文件中出现的次数
}
