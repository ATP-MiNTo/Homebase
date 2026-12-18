// Command testapp is the small web app the process, supervisor and end-to-end tests run. It
// follows the app protocol: --port N, --no-browser, logs to stdout and stderr.
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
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
	hubRecord := flag.String("hub-record", "", "append the body of each signed POST to --hub-webhook to this file")
	hubWebhook := flag.String("hub-webhook", "/homebase/notify", "path that takes hub messages when --hub-record is set")
	openPath := flag.String("open-path", "", "serve POST on this path: the signed open call of an app with its own sign-in")
	window := flag.Bool("window", false, "Windows only: create an app window and helper windows; exit 0 when the app window gets WM_CLOSE, 3 when a helper does")
	windowHidden := flag.Bool("window-hidden", false, "Windows only: like --window, with the app window hidden")
	installUpdate := flag.Bool("install-update", false, "install mode: print a line, optionally start a long-lived child (TESTAPP_INSTALL_CHILD), exit with TESTAPP_INSTALL_EXIT")
	sleepFor := flag.Duration("sleep-for", 0, "sleep this long, then exit")
	flag.Parse()

	// TESTAPP_EXIT sets --exit from the environment, for a run whose arguments the test does not
	// control (a desktop build is always started with exactly --port N).
	if v, err := strconv.Atoi(os.Getenv("TESTAPP_EXIT")); err == nil {
		*exit = v
	}

	// TESTAPP_DELAY sets --delay the same way.
	if d, err := time.ParseDuration(os.Getenv("TESTAPP_DELAY")); err == nil {
		*delay = d
	}

	fmt.Println("testapp starting")
	fmt.Println("args=" + strings.Join(os.Args[1:], " "))
	fmt.Fprintln(os.Stderr, "testapp stderr line")
	if os.Getenv("HOMEBASE_GIT_TOKEN") != "" {
		fmt.Println("LEAK: token in environment")
	}
	fmt.Println("HOMEBASE_URL=" + os.Getenv("HOMEBASE_URL"))
	fmt.Println("HOMEBASE_HUB_URL=" + os.Getenv("HOMEBASE_HUB_URL"))
	if os.Getenv("HOMEBASE_HUB_TOKEN") != "" {
		fmt.Println("hub token set")
	}
	if os.Getenv("HOMEBASE_DESKTOP_UPDATE") != "" {
		fmt.Println("HOMEBASE_DESKTOP_UPDATE=" + os.Getenv("HOMEBASE_DESKTOP_UPDATE"))
	}
	if *sleepFor > 0 {
		time.Sleep(*sleepFor)
		return
	}
	if *installUpdate {
		runInstall()
	}
	if *window || *windowHidden {
		if err := startWindow(!*windowHidden); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(5)
		}
	}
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
	if *hubRecord != "" {
		mux.HandleFunc("POST "+*hubWebhook, hubHandler(*hubRecord, os.Getenv("HOMEBASE_HUB_TOKEN")))
	}
	if *openPath != "" {
		mux.HandleFunc("POST "+*openPath, openHandler(os.Getenv("HOMEBASE_HUB_TOKEN"), time.Now))
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	_ = srv.Serve(ln)
}

// hubHandler takes a message from the hub: it checks the signature with the app's own token,
// appends the body as one line to file and answers 204. A wrong signature is 401.
func hubHandler(file, token string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		mac := hmac.New(sha256.New, []byte(token))
		mac.Write([]byte(r.Header.Get("X-HomeBase-Timestamp") + "."))
		mac.Write(body)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if token == "" || !hmac.Equal([]byte(want), []byte(r.Header.Get("X-HomeBase-Signature"))) {
			http.Error(w, "bad signature", http.StatusUnauthorized)
			return
		}
		f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // test helper writes where the test says
		if err != nil {
			http.Error(w, "record", http.StatusInternalServerError)
			return
		}
		_, _ = f.Write(append(body, '\n'))
		_ = f.Close()
		w.WriteHeader(http.StatusNoContent)
	}
}

// openMaxAge is how far the timestamp of an open call may be from now.
const openMaxAge = 5 * time.Minute

// openHandler answers the open call of HomeBase: it checks the signature with the app's own token
// and that the timestamp is fresh, then answers 200 with a sign-in path. Anything else is 401.
func openHandler(token string, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		ts := r.Header.Get("X-HomeBase-Timestamp")
		sec, err := strconv.ParseInt(ts, 10, 64)
		age := now().Sub(time.Unix(sec, 0))
		mac := hmac.New(sha256.New, []byte(token))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if token == "" || err != nil || age > openMaxAge || age < -openMaxAge ||
			!hmac.Equal([]byte(want), []byte(r.Header.Get("X-HomeBase-Signature"))) {
			http.Error(w, "bad signature", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"path":"/signed-in#t=abc"}`)
	}
}

// runInstall is install mode, the stand-in for an app that runs its installer: it prints one line,
// optionally leaves a child that outlives it (TESTAPP_INSTALL_CHILD, a duration, like an installer
// that keeps running after the program exits), and exits with TESTAPP_INSTALL_EXIT (default 0).
func runInstall() {
	fmt.Println("installing")
	if v := os.Getenv("TESTAPP_INSTALL_CHILD"); v != "" {
		self, _ := os.Executable()
		// No output pipes, so the parent's exit does not wait for the child.
		c := exec.Command(self, "--sleep-for", v) //nolint:gosec // test helper runs itself
		if err := c.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		fmt.Println("install child pid " + strconv.Itoa(c.Process.Pid))
	}
	code, _ := strconv.Atoi(os.Getenv("TESTAPP_INSTALL_EXIT"))
	os.Exit(code)
}
