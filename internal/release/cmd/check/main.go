// Command check tests the real release path without accessing any drives.
package main

import (
	"andromeda.usb/internal/release"
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	m, err := release.Latest(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s · %d bytes · SHA-256 %s\n", m.File, m.Size, m.SHA256)
	if len(os.Args) != 2 {
		return
	}
	prev := ""
	dest, err := release.Download(ctx, m, os.Args[1], func(phase string, n, total int64) {
		status := fmt.Sprintf("%s %d%%", phase, 100*n/total)
		if status != prev {
			fmt.Println(status)
			prev = status
		}
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("ISO verificada: %s\n", dest)
}
