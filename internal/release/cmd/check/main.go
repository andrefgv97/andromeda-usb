// Command check reads release metadata and optionally downloads an ISO.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"andromeda.usb/internal/release"
)

func main() {
	arch := flag.String("arch", release.X86, "arquitectura de la ISO (x86_64 o aarch64)")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Uso: check [-arch x86_64|aarch64] [carpeta]")
		fmt.Fprintln(flag.CommandLine.Output(), "Sin carpeta solo se consultan los metadatos. Con carpeta se descarga y verifica la ISO.")
		flag.PrintDefaults()
	}
	flag.Parse()
	if !release.Supported(*arch) || flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	m, err := release.Latest(ctx, *arch)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s · %d bytes · SHA-256 %s\n", m.File, m.Size, m.SHA256)
	if flag.NArg() == 0 {
		return
	}
	prev := ""
	dest, err := release.Download(ctx, m, flag.Arg(0), func(phase string, n, total int64) {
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
