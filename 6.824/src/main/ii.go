package main

import "os"
import "fmt"
import "mapreduce"

// 映射函数对输入的每一个部分各调用一次。
// 在这个框架中，key 是被处理的文件的文件名，
// value 是文件的内容。返回值应该是一个
// key/value 对的切片，每个键值对由一个 mapreduce.KeyValue 表示。
func mapF(document string, value string) (res []mapreduce.KeyValue) {
	// TODO: 你需要完善这个函数来实现倒排索引挑战
}

// 归约函数对 Map 产生的每个 key 调用一次，参数是
// 该 key 的字符串值列表（所有输入合并而成）。返回值
// 应该是该 key 的单个输出值。
func reduceF(key string, values []string) string {
	// TODO: 你需要完善这个函数来实现倒排索引挑战
}

// 可以用三种方式运行：
// 1) Sequential（例如: go run wc.go master sequential x1.txt .. xN.txt）
// 2) Master（例如: go run wc.go master localhost:7777 x1.txt .. xN.txt）
// 3) Worker（例如: go run wc.go worker localhost:7777 localhost:7778 &）
func main() {
	if len(os.Args) < 4 {
		fmt.Printf("%s: see usage comments in file\n", os.Args[0])
	} else if os.Args[1] == "master" {
		var mr *mapreduce.Master
		if os.Args[2] == "sequential" {
			mr = mapreduce.Sequential("iiseq", os.Args[3:], 3, mapF, reduceF)
		} else {
			mr = mapreduce.Distributed("iiseq", os.Args[3:], 3, os.Args[2])
		}
		mr.Wait()
	} else {
		mapreduce.RunWorker(os.Args[2], os.Args[3], mapF, reduceF, 100)
	}
}
