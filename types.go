package main

// Point represents a 2D coordinate in canvas-pixel space (320x200).
// For external API callers: scale to actual element dimensions as needed.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}
