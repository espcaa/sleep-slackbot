package main

import "strings"

func ProgressBar(filled float64, max float64) string {

	if max <= 0 {
		max = 1
	}

	percentage := filled / max
	if percentage < 0 {
		percentage = 0
	}
	if percentage > 1 {
		percentage = 1
	}

	const width = 20
	filledCount := int(percentage * width)
	emptyCount := width - filledCount

	return strings.Repeat("█", filledCount) + strings.Repeat("░", emptyCount)
}
