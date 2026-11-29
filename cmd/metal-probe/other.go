//go:build !darwin

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Println(`{"metal":false,"error":"metal-probe runs on macOS only"}`)
	os.Exit(1)
}
