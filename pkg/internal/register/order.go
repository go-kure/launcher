package register

import (
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

// registerOrder returns the indexes of files in the order to register them
// (go-kure/launcher#1873): each file after every file that provides a name it needs, and
// otherwise in the order given, so a build does not depend on how its files are named. At each
// step the earliest file whose needs are all registered comes next, so a file moves only as far
// as its needs force it, and files that need nothing keep the order given among themselves.
// provides[i] and needs[i] are the names of files[i]. A name a file provides itself, or that no
// file provides, adds no link: the registration judges it. Files that need each other in a
// cycle are refused, naming them in the order of the cycle; what names the kind of file.
func registerOrder(what string, files []string, provides, needs [][]string) ([]int, error) {
	providers := map[string][]int{}
	for i, names := range provides {
		for _, name := range names {
			providers[name] = append(providers[name], i)
		}
	}
	// after[i] lists the other files files[i] registers after.
	after := make([][]int, len(files))
	for i, names := range needs {
		for _, name := range names {
			for _, j := range providers[name] {
				if j != i && !slices.Contains(after[i], j) {
					after[i] = append(after[i], j)
				}
			}
		}
	}
	registered := make([]bool, len(files))
	ready := func(i int) bool {
		for _, j := range after[i] {
			if !registered[j] {
				return false
			}
		}
		return true
	}
	order := make([]int, 0, len(files))
	for len(order) < len(files) {
		next := -1
		for i := range files {
			if !registered[i] && ready(i) {
				next = i
				break
			}
		}
		if next < 0 {
			return nil, cycleError(what, files, registered, after)
		}
		registered[next] = true
		order = append(order, next)
	}
	return order, nil
}

// cycleError names a cycle among the files not registered: each of them waits for another of
// them, so a walk from the earliest along the first file each waits for meets a file twice.
func cycleError(what string, files []string, registered []bool, after [][]int) error {
	waitsFor := func(i int) int {
		k := slices.IndexFunc(after[i], func(j int) bool { return !registered[j] })
		return after[i][k]
	}
	var path []int
	i := slices.Index(registered, false)
	for !slices.Contains(path, i) {
		path = append(path, i)
		i = waitsFor(i)
	}
	cycle := append(slices.Clone(path[slices.Index(path, i):]), i)
	quoted := make([]string, len(cycle))
	for k, j := range cycle {
		quoted[k] = strconv.Quote(files[j])
	}
	return errors.Errorf("%s each need another to register first, in a cycle: %s", what, strings.Join(quoted, " -> "))
}
