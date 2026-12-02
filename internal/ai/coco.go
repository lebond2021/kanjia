package ai

// cocoLabels is the standard 80-class COCO label set used by YOLOv8/v11 exports.
var cocoLabels = [80]string{
	"person", "bicycle", "car", "motorcycle", "airplane", "bus", "train", "truck", "boat", "traffic light",
	"fire hydrant", "stop sign", "parking meter", "bench", "bird", "cat", "dog", "horse", "sheep", "cow",
	"elephant", "bear", "zebra", "giraffe", "backpack", "umbrella", "handbag", "tie", "suitcase", "frisbee",
	"skis", "snowboard", "sports ball", "kite", "baseball bat", "baseball glove", "skateboard", "surfboard", "tennis racket", "bottle",
	"wine glass", "cup", "fork", "knife", "spoon", "bowl", "banana", "apple", "sandwich", "orange",
	"broccoli", "carrot", "hot dog", "pizza", "donut", "cake", "chair", "couch", "potted plant", "bed",
	"dining table", "toilet", "tv", "laptop", "mouse", "remote", "keyboard", "cell phone", "microwave", "oven",
	"toaster", "sink", "refrigerator", "book", "clock", "vase", "scissors", "teddy bear", "hair drier", "toothbrush",
}

// Label returns the COCO label for a class index, or "object" when unknown.
func Label(class int) string {
	if class < 0 || class >= len(cocoLabels) {
		return "object"
	}
	return cocoLabels[class]
}

// Kind groups COCO classes into the event types the UI and notifications use.
func Kind(class int) string {
	switch class {
	case 0:
		return "person"
	case 1, 2, 3, 5, 7:
		return "vehicle"
	case 14, 15, 16, 17, 18, 19, 20, 21, 22, 23:
		return "pet"
	default:
		return "object"
	}
}

// Interesting reports whether a class is worth an event. Furniture and kitchen
// items are skipped: they produce noise on a fixed camera.
func Interesting(class int) bool {
	switch Kind(class) {
	case "person", "vehicle", "pet":
		return true
	}
	return false
}

// DefaultClasses returns the allowlist used when config does not override it.
func DefaultClasses() []int {
	return []int{0, 1, 2, 3, 5, 7, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23}
}
