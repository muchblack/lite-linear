package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/muchblack/lite-linear/internal/backup"
	"github.com/muchblack/lite-linear/internal/config"
	"github.com/muchblack/lite-linear/internal/httpapi"
	"github.com/muchblack/lite-linear/internal/service"
	"github.com/muchblack/lite-linear/internal/store"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "serve" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		return runWithStop(ctx, args, stdout, stderr, net.Listen, 20*time.Second)
	}
	return runWithListener(args, stdout, stderr, net.Listen)
}

func runWithListener(args []string, stdout, stderr io.Writer, listen func(string, string) (net.Listener, error)) int {
	return runWithStop(context.Background(), args, stdout, stderr, listen, 20*time.Second)
}

func runWithStop(stop context.Context, args []string, stdout, stderr io.Writer, listen func(string, string) (net.Listener, error), shutdownTimeout time.Duration) int {
	if len(args) >= 2 && args[0] == "import" && args[1] == "linear" {
		return runImportLinear(stop, args[2:], stdout, stderr)
	}
	if len(args) >= 2 && args[0] == "backup" && args[1] == "verify" {
		flags := flag.NewFlagSet("backup verify", flag.ContinueOnError)
		flags.SetOutput(stderr)
		file := flags.String("file", "", "完成的備份檔路徑")
		if err := flags.Parse(args[2:]); err != nil {
			return 1
		}
		if *file == "" || flags.NArg() != 0 {
			fmt.Fprintln(stderr, "usage: lite-linear backup verify --file <path>")
			return 1
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		version, err := backup.Verify(ctx, *file)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if _, err := fmt.Fprintf(stdout, "ok\t%d\n", version); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if len(args) > 0 && args[0] == "password-hash" {
		if len(args) != 1 {
			fmt.Fprintln(stderr, "usage: lite-linear password-hash")
			return 1
		}
		if err := passwordHash(os.Stdin, stdout, stderr); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	var key, name, nameZh, workspaceKey, color, idValue string
	var id int64
	var colorValue, nameZhValue *string
	commands := map[string]struct {
		flags  []string
		create func(context.Context, *service.Service) (string, error)
	}{
		"serve":  {},
		"backup": {},
		"oauth list": {nil, func(ctx context.Context, svc *service.Service) (string, error) {
			grants, err := svc.ListOAuthGrants(ctx)
			if err != nil {
				return "", err
			}
			var out strings.Builder
			for _, grant := range grants {
				used := "-"
				if grant.LastUsedAt.Valid {
					used = grant.LastUsedAt.String
				}
				fmt.Fprintf(&out, "%d\t%s\t%s\t%s\n", grant.ID, grant.ClientName, grant.CreatedAt, used)
			}
			return out.String(), nil
		}},
		"oauth revoke": {[]string{"id"}, func(ctx context.Context, svc *service.Service) (string, error) {
			err := svc.RevokeOAuthGrant(ctx, id)
			return fmt.Sprintf("revoked\t%d\n", id), err
		}},
		"workspace create": {[]string{"key", "name"}, func(ctx context.Context, svc *service.Service) (string, error) {
			w, err := svc.CreateWorkspace(ctx, "cli", key, name)
			return fmt.Sprintf("%s\t%s\n", w.Key, w.Name), err
		}},
		"project create": {[]string{"workspace", "key", "name", "name-zh"}, func(ctx context.Context, svc *service.Service) (string, error) {
			p, err := svc.CreateProject(ctx, "cli", workspaceKey, key, name, nameZhValue)
			return fmt.Sprintf("%s\t%s\t%s\n", p.WorkspaceKey, p.Key, p.Name), err
		}},
		"label create": {[]string{"workspace", "name", "color"}, func(ctx context.Context, svc *service.Service) (string, error) {
			l, err := svc.CreateLabel(ctx, "cli", workspaceKey, name, colorValue)
			return fmt.Sprintf("%s\t%s\t%s\n", workspaceKey, l.Name, l.Color), err
		}},
	}
	command := ""
	flagArgs := args
	if len(args) > 0 {
		command, flagArgs = args[0], args[1:]
		if command != "serve" && command != "backup" && len(args) > 1 {
			command, flagArgs = command+" "+args[1], args[2:]
		}
	}
	spec, ok := commands[command]
	if !ok {
		fmt.Fprintln(stderr, "usage: lite-linear serve | backup | backup verify --file <path> | workspace create | project create | label create | oauth list | oauth revoke --id <n> | import linear | password-hash")
		return 1
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", config.DefaultPath, "設定檔路徑")
	flagValues := map[string]struct {
		value *string
		usage string
	}{
		"key":       {&key, "識別 key"},
		"name":      {&name, "名稱"},
		"name-zh":   {&nameZh, "中文名稱（選填，1–100 字）"},
		"workspace": {&workspaceKey, "Workspace key（必填）"},
		"color":     {&color, "標籤顏色 #RRGGBB"},
		"id":        {&idValue, "OAuth 授權 ID（正整數，必填）"},
	}
	for _, name := range spec.flags {
		f := flagValues[name]
		flags.StringVar(f.value, name, "", f.usage)
	}
	if err := flags.Parse(flagArgs); err != nil {
		return 1
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected arguments")
		return 1
	}
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	if flags.Lookup("id") != nil {
		var err error
		id, err = strconv.ParseInt(idValue, 10, 64)
		if err != nil || id <= 0 {
			return fail(errors.New("usage: lite-linear oauth revoke --id <正整數> [--config <path>]"))
		}
	}
	if flags.Lookup("workspace") != nil && workspaceKey == "" {
		return fail(errors.New("--workspace 為必填"))
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "color" {
			colorValue = &color
		}
		if f.Name == "name-zh" {
			nameZhValue = &nameZh
		}
	})
	c, err := config.Load(*path)
	if err != nil {
		return fail(err)
	}
	if err := c.Validate(command == "serve"); err != nil {
		return fail(err)
	}
	if command == "backup" {
		if err := c.ValidateBackupDir(); err != nil {
			return fail(err)
		}
	}
	db, err := store.Open(c.DatabasePath)
	if err != nil {
		return fail(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.Migrate(ctx, db, store.Migrations); err != nil {
		return fail(err)
	}
	if command == "serve" {
		listener, err := listen("tcp", c.Listen)
		if err != nil {
			return fail(err)
		}
		defer listener.Close()
		logger := slog.New(slog.NewTextHandler(stderr, nil))
		schedulerCtx, stopScheduler := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			(&backup.Runner{DB: db, Dir: c.BackupDir, Logger: logger}).Schedule(schedulerCtx, nil)
		}()
		streams, endStreams := context.WithCancel(context.Background())
		defer endStreams()
		server := http.Server{Handler: httpapi.New(db, httpapi.Options{Config: c, Logger: logger, Streams: streams}), ReadHeaderTimeout: 5 * time.Second}
		server.RegisterOnShutdown(endStreams)
		served := make(chan error, 1)
		go func() { served <- server.Serve(listener) }()
		select {
		case err = <-served:
			stopScheduler()
			<-done
			return fail(err)
		case <-stop.Done():
		}
		stopScheduler()
		logger.Info("shutdown started")
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancelShutdown()
		err = server.Shutdown(shutdownCtx)
		if err != nil {
			logger.Error("shutdown deadline: force closing server", "error", err)
			if closeErr := server.Close(); closeErr != nil {
				logger.Error("shutdown force close", "error", closeErr)
			}
		}
		serveErr := <-served
		<-done
		if err != nil {
			return fail(err)
		}
		if !errors.Is(serveErr, http.ErrServerClosed) {
			return fail(serveErr)
		}
		logger.Info("shutdown complete")
		return 0
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	if command == "backup" {
		job, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		result, err := (&backup.Runner{DB: db, Dir: c.BackupDir, Logger: logger}).Run(job)
		if err != nil {
			return fail(err)
		}
		if _, err := fmt.Fprintf(stdout, "%s\t%d\n", result.Path, result.Size); err != nil {
			return fail(err)
		}
		return 0
	}
	svc := service.New(db, logger)
	line, err := spec.create(ctx, svc)
	if err != nil {
		return fail(err)
	}
	if _, err := io.WriteString(stdout, line); err != nil {
		return fail(err)
	}
	return 0
}

func passwordHash(stdin *os.File, stdout, stderr io.Writer) error {
	var password []byte
	if term.IsTerminal(int(stdin.Fd())) {
		read := func(prompt string) ([]byte, error) {
			fmt.Fprint(stderr, prompt)
			p, err := term.ReadPassword(int(stdin.Fd()))
			fmt.Fprintln(stderr)
			return p, err
		}
		var err error
		password, err = confirmedPassword(read)
		if err != nil {
			return err
		}
	} else {
		line, err := bufio.NewReader(io.LimitReader(stdin, 75)).ReadString('\n')
		if err != nil && err != io.EOF {
			return errors.New("無法讀取密碼")
		}
		if strings.HasSuffix(line, "\n") {
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		}
		password = []byte(line)
	}
	if len(password) == 0 || len(password) > 72 {
		return errors.New("密碼長度必須為 1–72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
	if err != nil {
		return errors.New("無法產生密碼雜湊")
	}
	_, err = fmt.Fprintln(stdout, string(hash))
	return err
}

func confirmedPassword(read func(string) ([]byte, error)) ([]byte, error) {
	p, err := read("密碼：")
	if err != nil {
		return nil, errors.New("無法讀取密碼")
	}
	confirm, err := read("再次輸入密碼：")
	if err != nil {
		return nil, errors.New("無法讀取密碼")
	}
	if string(p) != string(confirm) {
		return nil, errors.New("兩次密碼不一致")
	}
	return p, nil
}
