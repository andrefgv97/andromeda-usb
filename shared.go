package main

import (
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

const appVersion = "1.1.0"

//go:embed ui/* licenses/*
var assets embed.FS

var validImageName = regexp.MustCompile(`^andromeda-linux-[0-9]{1,8}(\.[0-9]{1,8}){1,3}-(x86_64|aarch64)\.iso$`).MatchString

func targetWarning(path string) string {
	if strings.HasSuffix(path, "-aarch64.iso") {
		return "\n\nEsta imagen requiere un destino ARM64 compatible. En Mac con Apple silicon se usa en una máquina virtual."
	}
	return ""
}

func nonce() string {
	var b [24]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func content(path string) string {
	data, err := assets.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return string(data)
}
func document(token string) string {
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(content(s))) }
	return strings.NewReplacer("@@TOKEN@@", token, "@@GALAXY@@", encode("ui/galaxy.jpg"), "@@LOGO@@", encode("ui/logo.svg"),
		"@@CSS@@", content("ui/styles.css"), "@@JS@@", content("ui/main.js")).Replace(content("ui/index.html"))
}
func notices() string {
	names, _ := assets.ReadDir("licenses")
	var all strings.Builder
	for _, n := range names {
		fmt.Fprintf(&all, "%s\n\n%s\n\n", n.Name(), content("licenses/"+n.Name()))
	}
	return all.String()
}
