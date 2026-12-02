// Command aitest is a development probe for the ONNX Runtime binding and the
// YOLO model: it prints the model's input/output description and runs one
// dummy inference so we can see the raw output tensor shape.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	ort "github.com/yalue/onnxruntime_go"
)

func main() {
	lib := flag.String("lib", "/vol5/1000/kanjia/lib/libonnxruntime.so", "path to libonnxruntime.so")
	model := flag.String("model", "/vol5/1000/kanjia/models/yolo11n.onnx", "path to the ONNX model")
	size := flag.Int("size", 640, "model input size")
	flag.Parse()

	ort.SetSharedLibraryPath(*lib)
	if err := ort.InitializeEnvironment(); err != nil {
		fmt.Fprintln(os.Stderr, "init:", err)
		os.Exit(1)
	}
	defer ort.DestroyEnvironment()
	fmt.Println("onnxruntime:", ort.GetVersion())

	inputs, outputs, err := ort.GetInputOutputInfo(*model)
	if err != nil {
		fmt.Fprintln(os.Stderr, "io info:", err)
		os.Exit(1)
	}
	for _, in := range inputs {
		fmt.Printf("in  %s %v %v\n", in.Name, in.Dimensions, in.DataType)
	}
	for _, out := range outputs {
		fmt.Printf("out %s %v %v\n", out.Name, out.Dimensions, out.DataType)
	}

	n := *size
	in := make([]float32, 3*n*n)
	for i := range in {
		in[i] = 0.5
	}
	inT, err := ort.NewTensor(ort.NewShape(1, 3, int64(n), int64(n)), in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "input tensor:", err)
		os.Exit(1)
	}
	defer inT.Destroy()

	outT, err := ort.NewEmptyTensor[float32](ort.NewShape(1, 84, 8400))
	if err != nil {
		fmt.Fprintln(os.Stderr, "output tensor:", err)
		os.Exit(1)
	}
	defer outT.Destroy()

	sess, err := ort.NewAdvancedSession(*model,
		[]string{inputs[0].Name}, []string{outputs[0].Name},
		[]ort.Value{inT}, []ort.Value{outT}, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "session:", err)
		os.Exit(1)
	}
	defer sess.Destroy()

	start := time.Now()
	for i := 0; i < 5; i++ {
		if err := sess.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "run:", err)
			os.Exit(1)
		}
	}
	elapsed := time.Since(start)
	data := outT.GetData()
	shape := outT.GetShape()
	fmt.Printf("shape=%v len=%d per-run=%s\n", shape, len(data), elapsed/5)
	max := float32(0)
	for _, v := range data {
		if v > max {
			max = v
		}
	}
	fmt.Printf("max=%.4f first=%v\n", max, data[:5])
}
