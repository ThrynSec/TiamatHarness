package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"

	"tiamat-harness/internal/app"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/store"
)

func ensureConsoleAdminAccount(st *store.Store, envPassword string) error {
	ctx := context.Background()
	count, err := st.CountUsers(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	fmt.Println("=======================================================")
	fmt.Println(" Tiamat Harness — Initial Admin Account Setup")
	fmt.Println("=======================================================")
	fmt.Println("No web user account exists yet. Creating 'admin' account.")

	password := strings.TrimSpace(envPassword)
	if password == "" {
		fd := int(os.Stdin.Fd())
		reader := bufio.NewReader(os.Stdin)
		for {
			fmt.Print("Enter password for admin (min 12 chars): ")
			var p1, p2 string
			if term.IsTerminal(fd) {
				b1, err := term.ReadPassword(fd)
				fmt.Println()
				if err != nil {
					return fmt.Errorf("read password: %w", err)
				}
				p1 = strings.TrimSpace(string(b1))
				if len(p1) < 12 {
					fmt.Println("Password must be at least 12 characters. Try again.")
					continue
				}
				fmt.Print("Confirm password: ")
				b2, err := term.ReadPassword(fd)
				fmt.Println()
				if err != nil {
					return fmt.Errorf("confirm password: %w", err)
				}
				p2 = strings.TrimSpace(string(b2))
			} else {
				line1, _ := reader.ReadString('\n')
				p1 = strings.TrimSpace(line1)
				if len(p1) < 12 {
					return fmt.Errorf("admin password must be at least 12 characters")
				}
				p2 = p1
			}
			if p1 != p2 {
				fmt.Println("Passwords do not match. Try again.")
				continue
			}
			password = p1
			break
		}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if _, err := st.CreateUser(ctx, store.User{
		Username:     "admin",
		PasswordHash: string(hash),
		Role:         "admin",
	}); err != nil {
		return err
	}
	fmt.Println("Created admin account ('admin'). You can now sign in via the web interface.")
	return nil
}

func main() {
	homeFlag := flag.String("home", "", "Path to Tiamat workspace directory (defaults to ~/.tiamat)")
	hostFlag := flag.String("host", "", "HTTP listen host override")
	portFlag := flag.Int("port", 0, "HTTP listen port override")
	adminPassFlag := flag.String("admin-password", os.Getenv("TIAMAT_ADMIN_PASSWORD"), "Optional initial admin password for non-interactive setup")
	flag.Parse()

	// Ensure initial admin account exists BEFORE starting the HTTP server.
	cfg, err := config.Load(*homeFlag)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	preStore, err := store.Open(cfg.DBPath())
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	if err := ensureConsoleAdminAccount(preStore, *adminPassFlag); err != nil {
		preStore.Close()
		log.Fatalf("admin account setup failed: %v", err)
	}
	preStore.Close()

	rt, err := app.Start(app.Options{
		HomeDir:            *homeFlag,
		Host:               *hostFlag,
		Port:               *portFlag,
		EnableDesktopToken: false,
	})
	if err != nil {
		log.Fatalf("start tiamat harness: %v", err)
	}

	log.Printf("Tiamat Harness listening on %s (workspace: %s)", rt.URL, rt.Config.HomeDir)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	log.Println("Shutting down Tiamat Harness...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := rt.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}
