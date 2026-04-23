//go:build ignore

package main

import (
	"fb-scrape/internal/facebook"
	"fmt"
)

func main() {
	status := facebook.ClassifySessionStatus("https://m.facebook.com/login/?refsrc=deprecated", "Facebook - log in or sign up", "email address or phone number")
	fmt.Println("Status:", status)
}
