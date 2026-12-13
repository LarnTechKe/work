package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/LarnTechKe/work/webui"
)

const defaultNamespace = "work"

var (
	configPath     = flag.String("config", "", "path to a workspace config file (.yaml, .yml or .json); overrides -redis/-database/-ns")
	redisAddr      = flag.String("redis", ":6379", "redis address (host:port or redis://:pass@host:port)")
	redisPassword  = flag.String("redis-password", "", "redis password (ignored for redis:// URLs, which carry their own)")
	redisDatabase  = flag.String("database", "0", "redis database the UI opens on; 0 defers to a database named in a redis:// URL path")
	redisNamespace = flag.String("ns", defaultNamespace, "redis namespace the UI opens on")
	webHostPort    = flag.String("listen", ":5040", "hostport to listen for HTTP JSON API")
	restrict       = flag.Bool("restrict", false, "only serve the databases and namespaces the workspaces declare (same as 'restrict: true' in the config file)")
	allowedHosts   = flag.String("allowed-hosts", "", "comma-separated host names the server answers to, e.g. localhost,127.0.0.1 (added to 'allowed_hosts' in the config file); empty accepts any")
)

func main() {
	flag.Parse()

	workspaces, options, err := loadWorkspaces()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	if *restrict {
		options.Restrict = true
	}
	for _, host := range strings.Split(*allowedHosts, ",") {
		if host = strings.TrimSpace(host); host != "" {
			options.AllowedHosts = append(options.AllowedHosts, host)
		}
	}

	// Build the server before printing anything about the workspaces: it
	// validates each address, and its errors leave the address out.
	server, err := webui.NewServerWithOptions(workspaces, *webHostPort, options)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}

	fmt.Println("Starting workwebui:")
	fmt.Println("listen = ", *webHostPort)
	for _, ws := range workspaces {
		fmt.Printf("workspace %q = %s db %d, namespace %q\n",
			ws.Name, webui.RedactAddress(ws.Addr), ws.DefaultDB(), ws.Namespace)
	}
	if options.Restrict {
		fmt.Println("restrict = on: only the databases and namespaces listed above are served")
	}
	if len(options.AllowedHosts) > 0 {
		fmt.Println("allowed hosts = ", strings.Join(options.AllowedHosts, ", "))
	}

	server.Start()

	c := make(chan os.Signal, 1)
	// SIGTERM is what docker stop and Kubernetes send.
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)

	<-c

	server.Stop()

	fmt.Println("\nQuitting...")
}

// loadWorkspaces builds the workspace list from -config, falling back to the
// single workspace described by the individual flags.
func loadWorkspaces() ([]webui.Workspace, webui.Options, error) {
	if *configPath != "" {
		warnConfigPermissions(*configPath)
		return loadConfig(*configPath)
	}

	database, err := strconv.Atoi(*redisDatabase)
	if err != nil {
		return nil, webui.Options{}, fmt.Errorf("%v is not a valid database value", *redisDatabase)
	}

	return []webui.Workspace{{
		Name:      "default",
		Addr:      *redisAddr,
		Password:  *redisPassword,
		DB:        database,
		Namespace: *redisNamespace,
	}}, webui.Options{}, nil
}
