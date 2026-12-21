package main

// xboardDefaultPanel is the Xboard panel address filled in on the login
// screen. Leave empty to require the user to type it; set it at build time:
//
//	MYGO_LDFLAGS="-X main.xboardDefaultPanel=https://panel.example.com" go tool mygo build
//
// or edit the string below.
var xboardDefaultPanel = "https://app.117741.xyz"
