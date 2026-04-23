package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"fb-scrape/internal/downloader"
	"fb-scrape/internal/facebook"
	"fb-scrape/internal/output"
	"fb-scrape/internal/session"
)

const usageText = `fb-scrape - Facebook media downloader and profile scraper

Commands:
  download  Download media and metadata from a Facebook reel/post URL
  profile   Lookup an exact Facebook username/profile and dump JSON

Examples:
  fb-scrape download --url https://www.facebook.com/reel/123 --cookies cookies.txt --out ./output
  fb-scrape profile --username zuck --cookies cookies.txt --out ./output
`

type commonFlags struct {
	Cookies       string
	Out           string
	Raw           bool
	Timeout       time.Duration
	Headless      bool
	LimitPosts    int
	LimitComments int
	Browser       string
}

type cookieDeps struct {
	loadCookies     func(path string) ([]*http.Cookie, error)
	validateCookies func(cookies []*http.Cookie, now time.Time) error
}

var defaultCookieDeps = cookieDeps{
	loadCookies:     session.LoadNetscapeCookies,
	validateCookies: session.ValidateCookies,
}

func Run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usageText)
		return 1
	}

	switch args[0] {
	case "download":
		return runDownload(args[1:])
	case "profile":
		return runProfile(args[1:])
	case "-h", "--help", "help":
		fmt.Fprint(os.Stdout, usageText)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], usageText)
		return 1
	}
}

func runDownload(args []string) int {
	var inputURL string
	flags := flag.NewFlagSet("download", flag.ContinueOnError)
	common := bindCommonFlags(flags)
	flags.StringVar(&inputURL, "url", "", "Facebook reel/post URL to download")
	flags.SetOutput(os.Stderr)
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if inputURL == "" {
		fmt.Fprintln(os.Stderr, "--url is required")
		return 1
	}

	rootCtx, cancel := newRootContext()
	defer cancel()

	jobDir, jobID, err := output.NewJobDir(common.Out, "download")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	manifest, execErr := executeDownload(rootCtx, inputURL, *common, jobID, jobDir)
	if manifest != nil {
		manifestPath := filepath.Join(jobDir, "manifest.json")
		if err := output.WriteJSON(manifestPath, manifest); err != nil {
			fmt.Fprintf(os.Stderr, "write manifest: %v\n", err)
			if execErr == nil {
				execErr = err
			}
		}
	}

	if execErr != nil {
		fmt.Fprintf(os.Stderr, "download failed: %v\n", execErr)
		return 1
	}

	fmt.Println(filepath.Join(jobDir, "manifest.json"))
	return 0
}

func runProfile(args []string) int {
	var username string
	flags := flag.NewFlagSet("profile", flag.ContinueOnError)
	common := bindCommonFlags(flags)
	flags.StringVar(&username, "username", "", "Facebook username or profile URL")
	flags.SetOutput(os.Stderr)
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if username == "" {
		fmt.Fprintln(os.Stderr, "--username is required")
		return 1
	}

	rootCtx, cancel := newRootContext()
	defer cancel()

	jobDir, jobID, err := output.NewJobDir(common.Out, "profile")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	dump, execErr := executeProfile(rootCtx, username, *common, jobID, jobDir)
	if dump != nil {
		profilePath := filepath.Join(jobDir, "profile.json")
		if err := output.WriteJSON(profilePath, dump); err != nil {
			fmt.Fprintf(os.Stderr, "write profile dump: %v\n", err)
			if execErr == nil {
				execErr = err
			}
		}
	}

	if execErr != nil {
		fmt.Fprintf(os.Stderr, "profile scrape failed: %v\n", execErr)
		return 1
	}

	fmt.Println(filepath.Join(jobDir, "profile.json"))
	return 0
}

func bindCommonFlags(flags *flag.FlagSet) *commonFlags {
	common := &commonFlags{}
	flags.StringVar(&common.Cookies, "cookies", "cookies.txt", "Path to valid Netscape cookies.txt")
	flags.StringVar(&common.Out, "out", "output", "Directory for JSON and media output")
	flags.BoolVar(&common.Raw, "raw", true, "Store raw HTML/resource/extraction artifacts")
	flags.DurationVar(&common.Timeout, "timeout", 90*time.Second, "Browser/job timeout")
	flags.BoolVar(&common.Headless, "headless", true, "Run browser in headless mode")
	flags.IntVar(&common.LimitPosts, "limit-posts", 10, "Number of profile posts to collect")
	flags.IntVar(&common.LimitComments, "limit-comments", 20, "Number of top-level comments to collect")
	flags.StringVar(&common.Browser, "browser", "", "Optional browser executable path")
	return common
}

func executeDownload(ctx context.Context, inputURL string, flags commonFlags, jobID, jobDir string) (*output.Manifest, error) {
	cookies, browser, client, err := bootstrap(ctx, flags)
	if err != nil {
		return nil, err
	}
	defer browser.Close()

	rawDir := ""
	if flags.Raw {
		rawDir = filepath.Join(jobDir, "_raw")
	}

	scraper := facebook.NewScraper(browser, client, cookies)
	manifest, scrapeErr := scraper.ScrapeContent(ctx, inputURL, jobID, facebook.ScrapeOptions{
		Timeout:       flags.Timeout,
		LimitComments: flags.LimitComments,
		RawDir:        rawDir,
	})
	if manifest == nil {
		return nil, scrapeErr
	}

	files, dlErrors := downloader.DownloadMedia(ctx, client, jobDir, manifest.Media)
	manifest.DownloadedFiles = files
	manifest.Errors = append(manifest.Errors, dlErrors...)
	if scrapeErr != nil {
		return manifest, scrapeErr
	}
	return manifest, collectErrors(manifest.Errors)
}

func executeProfile(ctx context.Context, input string, flags commonFlags, jobID, jobDir string) (*output.ProfileDump, error) {
	cookies, browser, client, err := bootstrap(ctx, flags)
	if err != nil {
		return nil, err
	}
	defer browser.Close()

	rawDir := ""
	if flags.Raw {
		rawDir = filepath.Join(jobDir, "_raw")
	}

	scraper := facebook.NewScraper(browser, client, cookies)
	dump, scrapeErr := scraper.ScrapeProfile(ctx, input, jobID, facebook.ScrapeOptions{
		Timeout:       flags.Timeout,
		LimitPosts:    flags.LimitPosts,
		LimitComments: flags.LimitComments,
		RawDir:        rawDir,
	})
	if dump == nil {
		return nil, scrapeErr
	}
	if scrapeErr != nil {
		return dump, scrapeErr
	}
	return dump, collectErrors(dump.Errors)
}

func bootstrap(ctx context.Context, flags commonFlags) ([]*http.Cookie, *session.Browser, *http.Client, error) {
	return bootstrapWithDeps(ctx, flags, defaultCookieDeps)
}

func bootstrapWithDeps(ctx context.Context, flags commonFlags, deps cookieDeps) ([]*http.Cookie, *session.Browser, *http.Client, error) {
	cookies, err := loadValidatedCookies(flags, deps)
	if err != nil {
		return nil, nil, nil, err
	}

	client, err := session.NewHTTPClient(cookies, flags.Timeout)
	if err != nil {
		return nil, nil, nil, err
	}

	browser, err := session.NewBrowser(ctx, session.BrowserConfig{
		Headless:   flags.Headless,
		Executable: flags.Browser,
	})
	if err != nil {
		return nil, nil, nil, err
	}

	return cookies, browser, client, nil
}

func loadValidatedCookies(flags commonFlags, deps cookieDeps) ([]*http.Cookie, error) {
	cookies, err := deps.loadCookies(flags.Cookies)
	if err != nil {
		return nil, err
	}
	if err := deps.validateCookies(cookies, time.Now()); err != nil {
		return nil, fmt.Errorf("invalid cookies in %s: %w", flags.Cookies, err)
	}
	return cookies, nil
}

func collectErrors(errs []output.JobError) error {
	if len(errs) == 0 {
		return nil
	}

	var combined error
	for _, item := range errs {
		combined = errors.Join(combined, fmt.Errorf("%s: %s", item.Stage, item.Message))
	}
	return combined
}

func newRootContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}
