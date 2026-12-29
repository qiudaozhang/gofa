package main

import (
	"fmt"
	"sort"
	"strings"

	"benchmark.local/app/model"
)

type Item struct {
	ID     int
	Label  string
	Weight int
}

func buildItems(count int) []Item {
	items := make([]Item, 0, count)
	for i := 0; i < count; i++ {
		label := fmt.Sprintf("item-%d-%d", i, i%13)
		items = append(items, Item{ID: i, Label: label, Weight: model.Score(i)})
	}
	return items
}

func RunWorkload(count int) int {
	filtered := make([]Item, 0, count)
	for _, item := range buildItems(count) {
		if item.Weight%3 != 0 {
			filtered = append(filtered, item)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].Weight < filtered[j].Weight })
	total := 0
	for _, item := range filtered {
		total += item.Weight + len(item.Label)
	}
	return total
}

func Render(count int) string {
	items := buildItems(count)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Weight < items[j].Weight })
	var out strings.Builder
	for i, item := range items {
		if i >= 20 {
			break
		}
		fmt.Fprintf(&out, "%d:%s:%d\n", item.ID, item.Label, item.Weight)
	}
	return out.String()
}

func main() {
	fmt.Println(RunWorkload(2000))
}
