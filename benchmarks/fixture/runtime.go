package main

import (
	"fmt"
	"sort"
	"strconv"
)

type Row struct {
	ID     int
	Label  string
	Weight int
}

func buildRows(count int) []Row {
	rows := make([]Row, 0, count)
	for i := 0; i < count; i++ {
		label := "row-" + strconv.Itoa(i) + "-" + strconv.Itoa(i%13)
		rows = append(rows, Row{ID: i, Label: label, Weight: (i*37 + 11) % 101})
	}
	return rows
}

func RunWorkload(count int) int {
	rows := buildRows(count)
	filtered := make([]Row, 0, len(rows))
	for _, row := range rows {
		if row.Weight%3 != 0 {
			filtered = append(filtered, row)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].Weight < filtered[j].Weight })
	total := 0
	for _, row := range filtered {
		total += row.Weight + len(row.Label)
	}
	return total
}

func main() {
	fmt.Println(RunWorkload(1200))
}
