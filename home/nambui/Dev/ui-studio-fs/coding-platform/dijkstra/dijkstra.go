package dijkstra

import (
	"container/heap"
	"math"
)

// Graph represents a graph using adjacency list
type Graph map[int]map[int]int

// Edge represents an edge in the graph
type Edge struct {
	To   int
	Weight int
}

// PriorityQueue implements heap.Interface for Item slices
type PriorityQueue []*Item

// Item represents a priority queue item
type Item struct {
	node     int
	distance int
	index    int
}

// Len returns the length of the priority queue
func (pq PriorityQueue) Len() int { return len(pq) }

// Less compares two items by distance
func (pq PriorityQueue) Less(i, j int) bool {
	return pq[i].distance < pq[j].distance
}

// Swap swaps two items in the priority queue
func (pq PriorityQueue) Swap(i, j int) {
	pq[i], pq[j] = pq[j], pq[i]
	pq[i].index = i
	pq[j].index = j
}

// Push adds an item to the priority queue
func (pq *PriorityQueue) Push(x interface{}) {
	n := len(*pq)
	item := x.(*Item)
	item.index = n
	*pq = append(*pq, item)
}

// Pop removes and returns the minimum item from the priority queue
func (pq *PriorityQueue) Pop() interface{} {
	old := *pq
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	item.index = -1
	*pq = old[0 : n-1]
	return item
}

// Dijkstra finds the shortest paths from source to all other nodes
func Dijkstra(graph Graph, source int) (map[int]int, map[int]int) {
	if _, exists := graph[source]; !exists {
		return nil, nil
	}

	// Initialize distances
	distances := make(map[int]int)
	previous := make(map[int]int)
	for node := range graph {
		distances[node] = math.MaxInt32
		previous[node] = -1
	}
	distances[source] = 0

	// Initialize priority queue
	pq := make(PriorityQueue, 0)
	heap.Init(&pq)

	// Add source node to queue
	heap.Push(&pq, &Item{
		node:     source,
		distance: 0,
	})

	// Track visited nodes
	visited := make(map[int]bool)

	for pq.Len() > 0 {
		// Get node with minimum distance
		current := heap.Pop(&pq).(*Item)
		node := current.node

		// Skip if already visited
		if visited[node] {
			continue
		}
		visited[node] = true

		// Update distances for neighbors
		for neighbor, weight := range graph[node] {
			if !visited[neighbor] {
				newDist := distances[node] + weight
				if newDist < distances[neighbor] {
					distances[neighbor] = newDist
					previous[neighbor] = node

					// Update priority queue
					heap.Push(&pq, &Item{
						node:     neighbor,
						distance: newDist,
					})
				}
			}
		}
	}

	return distances, previous
}

// GetPath reconstructs the path from source to destination
func GetPath(previous map[int]int, destination int) []int {
	if _, exists := previous[destination]; !exists {
		return nil
	}

	path := []int{}
	current := destination

	for current != -1 {
		path = append(path, current)
		current = previous[current]
	}

	// Reverse the path
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}

	return path
}