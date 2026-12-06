// Command testapp is the small web app the process, supervisor and end-to-end tests run. It
// follows the app protocol: --port N, --no-browser, logs to stdout and stderr.
package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"time"
)

func main() {
	port := flag.Int("port", 0, "port to listen on")
	flag.Bool("no-browser", false, "ignored")
	exit := flag.Int("exit", -1, "exit with this code after printing, without listening")
	child := flag.Bool("child", false, "start a child that sleeps, and print its pid")
	sleep := flag.Bool("sleep", false, "sleep forever")
	delay := flag.Duration("delay", 0, "wait before listening, to simulate a build")
	failIf := flag.String("fail-if-file", "", "exit with code 4 when this file exists in the working directory")
	flag.Parse()

	fmt.Println("testapp starting")
	fmt.Fprintln(os.Stderr, "testapp stderr line")
	if os.Getenv("HOMEBASE_GIT_TOKEN") != "" {
		fmt.Println("LEAK: token in environment")
	}
	fmt.Println("HOMEBASE_URL=" + os.Getenv("HOMEBASE_URL"))
	if *sleep {
		time.Sleep(time.Hour)
		return
	}
	if *child {
		self, _ := os.Executable()
		c := exec.Command(self, "--sleep") //nolint:gosec // test helper runs itself
		if err := c.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		fmt.Println("child pid " + strconv.Itoa(c.Process.Pid))
	}
	if *failIf != "" {
		if _, err := os.Stat(*failIf); err == nil {
			fmt.Fprintln(os.Stderr, "build failed: "+*failIf+" exists")
			os.Exit(4)
		}
	}
	if *exit >= 0 {
		os.Exit(*exit)
	}
	time.Sleep(*delay)
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(*port))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Println("listening on " + ln.Addr().String())
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "app", Value: "1", Domain: "127.0.0.1", Path: "/"})
		fmt.Fprintf(w, "testapp host=%s xfh=%s origin=%s port=%d", r.Host, r.Header.Get("X-Forwarded-Host"),
			r.Header.Get("Origin"), ln.Addr().(*net.TCPAddr).AddrPort().Port())
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+"/", http.StatusFound)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	_ = srv.Serve(ln)
}
