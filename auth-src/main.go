package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/irsyadulibad/degonet-ovpn/auth-go/api"
	"github.com/irsyadulibad/degonet-ovpn/auth-go/cmd"
	"github.com/irsyadulibad/degonet-ovpn/auth-go/output"
)

func main() {
	if err := loadEnv(); err != nil {
		output.Error(fmt.Sprintf("Load env: %v", err))
		os.Exit(1)
	}

	dbFile := getEnv("DB_FILE", "/etc/openvpn/data/users.sqlite")
	if err := initDatabase(dbFile); err != nil {
		output.Error(fmt.Sprintf("Database error: %v", err))
		os.Exit(1)
	}
	defer db.Close()

	auth := &AuthService{}
	ccd := &CCDService{CCDDir: getEnv("CCD_DIR", "/etc/openvpn/ccds")}
	defaultNetmask := getEnv("DEFAULT_NETMASK", "255.255.255.0")

	username := os.Getenv("username")
	if username != "" {
		runAuthMode(auth, ccd, username)
		return
	}

	if len(os.Args) < 2 {
		showUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "add":
		addCmd := &cmd.AddCommand{Auth: auth, CCD: ccd, Netmask: defaultNetmask}
		os.Exit(addCmd.Run(os.Args[2:]))

	case "delete":
		delCmd := &cmd.DeleteCommand{
			Auth: auth, CCD: ccd, Sessions: newManagement(),
			NotConnected: func(err error) bool { return errors.Is(err, api.ErrClientNotFound) },
		}
		os.Exit(delCmd.Run(os.Args[2:]))

	case "list":
		listCmd := &cmd.ListCommand{Auth: auth}
		os.Exit(listCmd.Run())

	case "serve":
		runServe(auth, ccd, os.Args[2:])

	case "check":
		// Dipanggil entrypoint sebelum OpenVPN start: konfigurasi API yang
		// tidak aman membuat container gagal start, bukan berjalan diam-diam.
		if _, _, err := serveConfig(os.Args[2:]); err != nil {
			output.Error(err.Error())
			os.Exit(1)
		}
		output.Success("Konfigurasi API aman.")

	default:
		showUsage()
		os.Exit(1)
	}
}

func runAuthMode(auth *AuthService, ccd *CCDService, username string) {
	password := os.Getenv("password")

	user, found, err := auth.Login(username, password)
	if err != nil || user == nil || !found {
		os.Exit(1)
	}

	ccd.Create(user)
	os.Exit(0)
}

func newManagement() *api.Management {
	return &api.Management{Addr: getEnv("MGMT_ADDR", "localhost:7505")}
}

func runServe(auth *AuthService, ccd *CCDService, args []string) {
	apiKey, listen, err := serveConfig(args)
	if err != nil {
		output.Error(err.Error())
		os.Exit(1)
	}

	handler := &api.Handler{
		Auth:           auth,
		CCD:            ccd,
		Mgmt:           newManagement(),
		APIKey:         apiKey,
		VPNSubnet:      getEnv("VPN_SUBNET", "11.11.0.0/24"),
		DefaultNetmask: getEnv("DEFAULT_NETMASK", "255.255.255.0"),
	}
	router := api.NewRouter(apiKey, handler, webFS())

	output.Header("OpenVPN HTTP API")
	fmt.Printf("  Listening on %s\n", strings.Join(listen, ", "))
	fmt.Println("  Endpoints:")
	fmt.Println("    POST   /api/login                  (public, web UI)")
	fmt.Println("    POST   /api/logout                 (public, web UI)")
	fmt.Println("    GET    /api/health                 (X-API-Key)")
	fmt.Println("    GET    /api/config                 (X-API-Key)")
	fmt.Println("    GET    /api/status                 (X-API-Key)")
	fmt.Println("    GET    /api/users                  (X-API-Key)")
	fmt.Println("    POST   /api/users                  (X-API-Key)")
	fmt.Println("    PUT    /api/users/{username}       (X-API-Key)")
	fmt.Println("    DELETE /api/users/{username}       (X-API-Key)")
	fmt.Println("    POST   /api/users/{username}/kick  (X-API-Key)")

	errs := make(chan error, len(listen))
	for _, addr := range listen {
		srv := &http.Server{Addr: addr, Handler: router, ReadHeaderTimeout: 10 * time.Second}
		go func() { errs <- srv.ListenAndServe() }()
	}
	output.Success("Server started.")
	if err := <-errs; err != nil {
		output.Error(fmt.Sprintf("Server error: %v", err))
		os.Exit(1)
	}
}

// weakAPIKeys adalah nilai bawaan atau contoh yang tidak boleh dipakai.
var weakAPIKeys = map[string]bool{
	"changeme": true, "change-me": true, "your-secret-key": true, "secret": true,
	"password": true, "apikey": true, "api-key": true, "degonet": true,
}

// serveConfig membaca API_KEY dan alamat dengar API. API tidak boleh
// mendengarkan semua antarmuka: di container, interface tun ikut terpasang,
// sehingga router bisa menjangkau API lewat tunnel.
func serveConfig(args []string) (string, []string, error) {
	apiKey := getEnv("API_KEY", "")
	switch {
	case apiKey == "":
		return "", nil, fmt.Errorf("API_KEY tidak diset. Buat dengan ./manage.sh secret")
	case weakAPIKeys[strings.ToLower(apiKey)]:
		return "", nil, fmt.Errorf("API_KEY masih nilai bawaan (%q). Buat yang acak dengan ./manage.sh secret", apiKey)
	case len(apiKey) < 16:
		return "", nil, fmt.Errorf("API_KEY terlalu pendek (%d karakter); minimal 16, disarankan 64 (./manage.sh secret)", len(apiKey))
	}

	port := getEnv("API_PORT", "8080")

	for i := 0; i < len(args); i++ {
		if args[i] == "--port" && i+1 < len(args) {
			port = args[i+1]
			i++
		} else if strings.HasPrefix(args[i], "--port=") {
			port = strings.TrimPrefix(args[i], "--port=")
		}
	}

	// API_LISTEN: daftar host:port dipisah koma, misalnya
	// "127.0.0.1:80,10.10.0.2:80". Tanpa API_LISTEN hanya loopback.
	raw := getEnv("API_LISTEN", "127.0.0.1:"+port)
	var listen []string
	for _, addr := range strings.Split(raw, ",") {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			continue
		}
		host, p, err := net.SplitHostPort(addr)
		if err != nil || p == "" {
			return "", nil, fmt.Errorf("API_LISTEN %q harus host:port", addr)
		}
		ip := net.ParseIP(host)
		if host == "" || (ip != nil && ip.IsUnspecified()) {
			return "", nil, fmt.Errorf("API_LISTEN %q mendengarkan semua antarmuka, termasuk tunnel router; pakai alamat tertentu (127.0.0.1, IP jaringan docker, atau IP Tailscale)", addr)
		}
		listen = append(listen, addr)
	}
	if len(listen) == 0 {
		return "", nil, fmt.Errorf("API_LISTEN kosong")
	}
	return apiKey, listen, nil
}

func showUsage() {
	output.Header("OpenVPN Auth CLI")
	output.Error("Command tidak dikenal. Gunakan salah satu: add, delete, list, serve, check")
	fmt.Println("Contoh:")
	fmt.Println("  auth add <username> <ip> <password> [netmask]")
	fmt.Println("  auth delete <username> [username...] [-y]")
	fmt.Println("  auth delete                 (pilih banyak user secara interaktif)")
	fmt.Println("  auth list")
	fmt.Println("  auth serve [--port <port>]   (alamat dengar: API_LISTEN)")
	fmt.Println("  auth check                   (cek API_KEY dan API_LISTEN)")
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func loadEnv() error {
	paths := []string{".env"}

	if execPath, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(execPath), ".env"))
	}
	if cwd, err := os.Getwd(); err == nil {
		paths = append(paths, filepath.Join(cwd, ".env"))
	}

	for _, envPath := range paths {
		data, err := os.ReadFile(envPath)
		if err != nil {
			continue
		}

		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) != 2 {
				continue
			}
			key := strings.TrimSpace(parts[0])
			val := strings.TrimSpace(parts[1])
			if os.Getenv(key) == "" && val != "" {
				os.Setenv(key, val)
			}
		}
		return nil
	}
	return nil
}
