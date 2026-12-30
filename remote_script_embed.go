package main

import "embed"

//go:embed remote-script/abletonosc/*.py
var remoteScriptFS embed.FS
