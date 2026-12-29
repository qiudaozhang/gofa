package model

func Score(n int) int {
	return (n*37 + 11) % 101
}
