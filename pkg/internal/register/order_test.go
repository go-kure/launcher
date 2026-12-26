package register

import (
	"slices"
	"testing"
)

func TestRegisterOrder(t *testing.T) {
	files := []string{"a", "b", "c", "d"}
	cases := []struct {
		name            string
		provides, needs [][]string
		want            []int
	}{
		{"no link keeps the order given", [][]string{{"A"}, {"B"}, {"C"}, {"D"}}, [][]string{nil, nil, nil, nil}, []int{0, 1, 2, 3}},
		// a waits for c; b and c need nothing, so they keep their order and a goes right after c.
		{"a file moves only as far as it must", [][]string{{"A"}, {"B"}, {"C"}, {"D"}}, [][]string{{"C"}, nil, nil, nil}, []int{1, 2, 0, 3}},
		{"a chain", [][]string{{"A"}, {"B"}, {"C"}, {"D"}}, [][]string{{"B"}, {"D"}, nil, nil}, []int{2, 3, 1, 0}},
		{"its own name and an unknown name add no link", [][]string{{"A"}, {"B"}, {"C"}, {"D"}}, [][]string{{"A", "X"}, nil, nil, nil}, []int{0, 1, 2, 3}},
		{"every provider of a name", [][]string{{"A"}, {"N"}, {"N"}, {"D"}}, [][]string{{"N"}, nil, nil, nil}, []int{1, 2, 0, 3}},
		{"a file that needs one already before it stays", [][]string{{"A"}, {"B"}, {"C"}, {"D"}}, [][]string{nil, nil, {"A"}, nil}, []int{0, 1, 2, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := registerOrder("files", files, tc.provides, tc.needs)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("order = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRegisterOrder_CycleNamesItsFiles(t *testing.T) {
	// d needs b, b needs c, c needs b: a is outside the cycle and d only reaches it.
	_, err := registerOrder("files", []string{"a", "b", "c", "d"},
		[][]string{{"A"}, {"B"}, {"C"}, {"D"}}, [][]string{nil, {"C"}, {"B"}, {"B"}})
	want := `files each need another to register first, in a cycle: "b" -> "c" -> "b"`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}
