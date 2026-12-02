package main

import (
	"fmt"
	"os"

	ort "github.com/yalue/onnxruntime_go"

	"kanjia/internal/ai"
)

func main() {
	lib := os.Getenv("ORT_LIB")
	if lib == "" {
		lib = "/vol5/1000/kanjia/lib/libonnxruntime.so"
	}
	if err := ai.Init(lib); err != nil {
		fmt.Println("init:", err)
		os.Exit(1)
	}
	for _, m := range os.Args[1:] {
		in, out, err := ort.GetInputOutputInfo(m)
		if err != nil {
			fmt.Println(m, "err:", err)
			continue
		}
		fmt.Println("==", m)
		for _, v := range in {
			fmt.Printf("  in  %-24s %v %v\n", v.Name, v.Dimensions, v.DataType)
		}
		for _, v := range out {
			fmt.Printf("  out %-24s %v %v\n", v.Name, v.Dimensions, v.DataType)
		}
	}
}
