package runtime

import (
	"testing"

	"kanjia/internal/face"
)

func vec(v ...float32) []float32 { return v }

func TestGrowClustersPullsTheSameFaceTogether(t *testing.T) {
	items := []clusterItem{
		{id: 1, quality: 0.9, vec: vec(1, 0, 0, 0)},
		{id: 2, quality: 0.8, vec: vec(0.98, 0.18, 0, 0)},
		{id: 3, quality: 0.7, vec: vec(0.99, -0.15, 0, 0)},
		{id: 4, quality: 0.6, vec: vec(0, 1, 0, 0)},
		{id: 5, quality: 0.5, vec: vec(0.1, 0.99, 0, 0)},
		{id: 6, quality: 0.4, vec: vec(-0.08, 0.99, 0, 0)},
		{id: 7, quality: 0.3, vec: vec(0, 0, 1, 0)},
	}
	groups := growClusters(items, 3, 0.7)
	if len(groups) != 2 {
		t.Fatalf("want two groups, got %d: %v", len(groups), groups)
	}
	if len(groups[0]) != 3 || len(groups[1]) != 3 {
		t.Fatalf("each group should hold three crops, got %v", groups)
	}
	ids := func(g []int) []int64 {
		out := make([]int64, len(g))
		for i, m := range g {
			out[i] = items[m].id
		}
		return out
	}
	if fmtIDs := ids(groups[0]); fmtIDs[0] != 1 || fmtIDs[1] != 2 || fmtIDs[2] != 3 {
		t.Fatalf("first group should be 1,2,3, got %v", fmtIDs)
	}
	if fmtIDs := ids(groups[1]); fmtIDs[0] != 4 || fmtIDs[1] != 5 || fmtIDs[2] != 6 {
		t.Fatalf("second group should be 4,5,6, got %v", fmtIDs)
	}
}

func TestGrowClustersIgnoresGroupsThatAreTooSmall(t *testing.T) {
	items := []clusterItem{
		{id: 1, vec: vec(1, 0, 0, 0)},
		{id: 2, vec: vec(0.99, 0.1, 0, 0)},
		{id: 3, vec: vec(0, 1, 0, 0)},
	}
	if groups := growClusters(items, 3, 0.7); len(groups) != 0 {
		t.Fatalf("a pair is not a group of three, got %v", groups)
	}
	if groups := growClusters(items, 2, 0.7); len(groups) != 1 || len(groups[0]) != 2 {
		t.Fatalf("minSize 2 should keep the pair, got %v", groups)
	}
}

func TestGrowClustersRaisesTheBarWhenAsked(t *testing.T) {
	items := []clusterItem{
		{id: 1, vec: vec(1, 0, 0, 0)},
		{id: 2, vec: vec(0.92, 0.39, 0, 0)}, // cosine 0.92 with the seed
		{id: 3, vec: vec(0.5, 0.87, 0, 0)},  // cosine 0.5: a different face
	}
	if groups := growClusters(items, 2, 0.8); len(groups) != 1 || len(groups[0]) != 2 {
		t.Fatalf("0.8 should keep only the pair, got %v", groups)
	}
	// A group of three needs the third member, and 0.95 excludes it.
	if groups := growClusters(items, 3, 0.8); len(groups) != 0 {
		t.Fatalf("the third crop is another face, got %v", groups)
	}
	if groups := growClusters(items, 2, 0.95); len(groups) != 0 {
		t.Fatalf("0.95 is stricter than the pair, got %v", groups)
	}
}

func TestMeanUnitsNormalises(t *testing.T) {
	items := []clusterItem{
		{id: 1, vec: vec(1, 0, 0, 0)},
		{id: 2, vec: vec(0, 1, 0, 0)},
	}
	got := meanUnits([]int{0, 1}, items)
	var norm float64
	for _, x := range got {
		norm += float64(x) * float64(x)
	}
	if norm < 0.999 || norm > 1.001 {
		t.Fatalf("centroid should be a unit vector, norm=%v", norm)
	}
	if got[0] < 0.7 || got[1] < 0.7 {
		t.Fatalf("centroid should sit between the two, got %v", got)
	}
}

func TestPersonCentroidsAveragesEachPerson(t *testing.T) {
	known := []face.Known{
		{PersonID: 22, Name: "奶奶", Vec: vec(1, 0, 0, 0)},
		{PersonID: 22, Name: "奶奶", Vec: vec(0.8, 0.6, 0, 0)},
		{PersonID: 28, Name: "爸", Vec: vec(0, 1, 0, 0)},
	}
	centroids, names := personCentroids(known)
	if names[22] != "奶奶" || names[28] != "爸" {
		t.Fatalf("names lost: %v", names)
	}
	if len(centroids) != 2 {
		t.Fatalf("want one centroid per person, got %d", len(centroids))
	}
	// The grandmother's average leans towards both her samples.
	if centroids[22][0] <= 0.8 || centroids[22][1] <= 0.2 {
		t.Fatalf("average not taken, got %v", centroids[22])
	}
}
