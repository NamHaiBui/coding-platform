package main

import (
	"fmt"
	"math"
)

// orangesRotting returns the minimum number of minutes until all fresh oranges become rotten
// Uses BFS approach - all rotten oranges rot their neighbors simultaneously
func orangesRotting(grid [][]int) int {
	if len(grid) == 0 || len(grid[0]) == 0 {
		return 0
	}

	rows, cols := len(grid), len(grid[0])
	freshCount := 0
	queue := [][]int{}

	// Count fresh oranges and add rotten oranges to queue
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if grid[r][c] == 2 {
				queue = append(queue, []int{r, c})
			} else if grid[r][c] == 1 {
				freshCount++
			}
		}
	}

	// No fresh oranges to rot
	if freshCount == 0 {
		return 0
	}

	// If no rotten oranges but there are fresh ones, impossible
	if len(queue) == 0 {
		return -1
	}

	// Directions: up, down, left, right
	dirs := [][]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}}
	minutes := 0

	// BFS
	for len(queue) > 0 {
		size := len(queue)
		rottedThisRound := false

		for i := 0; i < size; i++ {
			rotten := queue[i]

			for _, dir := range dirs {
				nr, nc := rotten[0]+dir[0], rotten[1]+dir[1]

				// Check bounds and if it's a fresh orange
				if nr >= 0 && nr < rows && nc >= 0 && nc < cols && grid[nr][nc] == 1 {
					grid[nr][nc] = 2
					queue = append(queue, []int{nr, nc})
					freshCount--
					rottedThisRound = true
				}
			}
		}

		queue = queue[size:]

		if rottedThisRound {
			minutes++
		}
	}

	// Check if any fresh oranges remain
	if freshCount > 0 {
		return -1
	}

	return minutes
}

func main() {
	// Test case 1: Normal case - should return 4
	grid1 := [][]int{
		{2, 1, 1},
		{1, 1, 0},
		{0, 1, 1},
	}
	fmt.Printf("Grid: %v\n", grid1)
	fmt.Printf("Result: %d (expected: 4)\n\n", orangesRotting(grid1))

	// Test case 2: Impossible case - should return -1
	grid2 := [][]int{
		{2, 1, 1},
		{0, 1, 1},
		{1, 0, 1},
	}
	fmt.Printf("Grid: %v\n", grid2)
	fmt.Printf("Result: %d (expected: -1)\n\n", orangesRotting(grid2))

	// Test case 3: No fresh oranges - should return 0
	grid3 := [][]int{
		{0, 2},
	}
	fmt.Printf("Grid: %v\n", grid3)
	fmt.Printf("Result: %d (expected: 0)\n\n", orangesRotting(grid3))

	// Test case 4: Single cell with fresh orange - should return -1
	grid4 := [][]int{
		{1},
	}
	fmt.Printf("Grid: %v\n", grid4)
	fmt.Printf("Result: %d (expected: -1)\n\n", orangesRotting(grid4))

	// Test case 5: Single cell with rotten orange - should return 0
	grid5 := [][]int{
		{2},
	}
	fmt.Printf("Grid: %v\n", grid5)
	fmt.Printf("Result: %d (expected: 0)\n\n", orangesRotting(grid5))

	// Test case 6: Single cell with empty - should return 0
	grid6 := [][]int{
		{0},
	}
	fmt.Printf("Grid: %v\n", grid6)
	fmt.Printf("Result: %d (expected: 0)\n\n", orangesRotting(grid6))

	// Test case 7: Empty grid - should return 0
	grid7 := [][]int{}
	fmt.Printf("Grid: %v\n", grid7)
	fmt.Printf("Result: %d (expected: 0)\n\n", orangesRotting(grid7))

	// Test case 8: All rotten - should return 0
	grid8 := [][]int{
		{2, 2, 2},
		{2, 2, 2},
	}
	fmt.Printf("Grid: %v\n", grid8)
	fmt.Printf("Result: %d (expected: 0)\n\n", orangesRotting(grid8))

	// Test case 9: Complex case with multiple rotten oranges
	grid9 := [][]int{
		{2, 0, 0},
		{0, 0, 0},
		{0, 0, 1},
	}
	fmt.Printf("Grid: %v\n", grid9)
	fmt.Printf("Result: %d (expected: -1)\n\n", orangesRotting(grid9))

	// Test case 10: All fresh - should return -1
	grid10 := [][]int{
		{1, 1, 1},
		{1, 1, 1},
	}
	fmt.Printf("Grid: %v\n", grid10)
	fmt.Printf("Result: %d (expected: -1)\n\n", orangesRotting(grid10))
}