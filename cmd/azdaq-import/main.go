// Command azdaq-import reads auction data from WoW SavedVariables (AZDAQ addon,
// DungeonsForever, Auctionator) and uploads it to an AZDAQ server.
//
//	# look first: parse and summarise, upload nothing
//	azdaq-import -dry-run
//
//	# upload once
//	AZDAQ_UPLOAD_TOKEN=... azdaq-import
//
//	# keep running: upload automatically after every /reload or logout
//	AZDAQ_UPLOAD_TOKEN=... azdaq-import -watch
//
// The WTF folder is found automatically in the usual install locations; use -wtf otherwise.
// Only auction prices leave the computer. Character GUIDs are replaced by a salted hash,
// and seller names are never read.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"time"

	"github.com/azdaq/azdaq-sync/importer"
	"github.com/azdaq/azdaq-sync/model"
	"github.com/azdaq/azdaq-sync/uploader"
)

const defaultServer = "https://www.azdaq.cn"

func main() {
	wtf := flag.String("wtf", "", "WTF folder, an account's SavedVariables folder, or one .lua file (default: found automatically)")
	server := flag.String("server", envOr("AZDAQ_SERVER", defaultServer), "AZDAQ server (default $AZDAQ_SERVER or "+defaultServer+")")
	token := flag.String("token", os.Getenv("AZDAQ_UPLOAD_TOKEN"), "upload token (default $AZDAQ_UPLOAD_TOKEN)")
	dry := flag.Bool("dry-run", false, "parse and print a summary, upload nothing")
	watch := flag.Bool("watch", false, "keep running and upload whenever the game saves (after /reload or logout)")
	interval := flag.Duration("interval", 10*time.Second, "how often -watch checks the files")
	salt := flag.String("salt", envOr("AZDAQ_OBSERVER_SALT", "azdaq"), "salt for hashing character IDs (default $AZDAQ_OBSERVER_SALT)")
	auMarket := flag.String("au-market", "", "market key for Auctionator data (default auctionator:<realm>)")
	auFaction := flag.String("au-faction", "", "faction for Auctionator realms without one: A, H or N (default ?)")
	tz := flag.Float64("tz", 8, "your computer's UTC offset in hours (Auctionator counts days in local time)")
	region := flag.Int("region", 0, "game region for Auctionator data (5 = China; default: taken from AZDAQ/DungeonsForever data)")
	flag.Parse()

	if *wtf == "" {
		*wtf = findWTF()
		if *wtf == "" {
			fail("could not find the game's WTF folder; pass it with -wtf\n  (for example \"/Applications/World of Warcraft/_forever_/WTF\")")
		}
		logf("game data: %s", *wtf)
	}
	opt := importer.Options{Salt: *salt, AuctionatorMarket: *auMarket, TZOffset: int64(*tz * 3600), Region: *region}
	if *auFaction != "" {
		f, err := model.ParseFaction(*auFaction)
		if err != nil || f == model.Unknown {
			fail("-au-faction must be A, H or N")
		}
		opt.AuctionatorFaction = f
	}
	if !*dry && *token == "" {
		fail("an upload token is required: -token or AZDAQ_UPLOAD_TOKEN (or use -dry-run)")
	}

	find := func() ([]string, error) { return importer.FindFiles(*wtf) }
	if *watch {
		if *dry {
			fail("-watch and -dry-run cannot be combined")
		}
		runWatch(find, uploader.New(*server, *token), opt, *interval)
		return
	}

	files, err := find()
	if err != nil {
		fail(err.Error())
	}
	if len(files) == 0 {
		fail("no AZDAQ.lua, Auctionator.lua or DungeonsForeverProf.lua found under " + *wtf +
			"\n  (the files are written when you /reload or log out after scanning the auction house)")
	}
	snaps := parseAll(files, opt, true)
	if len(snaps) == 0 {
		fail("nothing to upload")
	}
	if *dry {
		fmt.Printf("\ndry run: %d snapshots would be uploaded to %s\n", len(snaps), *server)
		return
	}
	st, err := uploader.New(*server, *token).Upload(context.Background(), snaps)
	printErrors(st)
	if err != nil {
		fail(err.Error())
	}
	fmt.Printf("\nuploaded to %s: %s\n", *server, st)
	if st.Failed > 0 {
		os.Exit(1)
	}
}

func runWatch(find func() ([]string, error), up *uploader.Client, opt importer.Options, interval time.Duration) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logf("watching for game saves every %s, uploading to %s (Ctrl-C to stop)", interval, up.Server)
	w := &uploader.Watcher{Find: find, Interval: interval}
	err := w.Run(ctx, func(files []string) bool {
		opt.Now = time.Now()
		snaps := parseAll(files, opt, false)
		if len(snaps) == 0 {
			return false
		}
		st, err := up.Upload(ctx, snaps)
		printErrors(st)
		switch {
		case errors.Is(err, uploader.ErrBadToken):
			fail(err.Error() + " — check AZDAQ_UPLOAD_TOKEN")
		case err != nil:
			logf("upload paused: %v (retrying in %s)", err, interval)
			return true
		case st.New+st.Failed > 0:
			logf("uploaded: %s", st)
		default:
			logf("nothing new to upload")
		}
		return false
	})
	if err != nil {
		fail(err.Error())
	}
	logf("stopped")
}

func parseAll(files []string, opt importer.Options, verbose bool) []model.Snapshot {
	// Auctionator last: AZDAQ and DungeonsForever data tell us the region its keys belong to.
	files = append([]string(nil), files...)
	sort.SliceStable(files, func(i, j int) bool {
		return filepath.Base(files[i]) != "Auctionator.lua" && filepath.Base(files[j]) == "Auctionator.lua"
	})
	var all []model.Snapshot
	for _, f := range files {
		if opt.Region == 0 && filepath.Base(f) == "Auctionator.lua" {
			for _, s := range all {
				if r := importer.RegionOf(s.Market); r > 0 {
					opt.Region = r
					break
				}
			}
		}
		res, err := importer.ParseFile(f, opt)
		if err != nil {
			logf("✗ %v", err)
			continue
		}
		if verbose {
			printSummary(res)
		} else {
			logf("read %s: %d snapshots", filepath.Base(f), len(res.Snapshots))
			for _, w := range res.Warnings {
				logf("  ! %s", w)
			}
		}
		all = append(all, res.Snapshots...)
	}
	return all
}

// findWTF looks in the usual install locations for the Forever client's WTF folder.
func findWTF() string {
	var roots []string
	switch runtime.GOOS {
	case "darwin":
		roots = []string{"/Applications/World of Warcraft"}
		if home, err := os.UserHomeDir(); err == nil {
			roots = append(roots, filepath.Join(home, "Applications", "World of Warcraft"))
		}
	case "windows":
		for _, pf := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
			if pf != "" {
				roots = append(roots, filepath.Join(pf, "World of Warcraft"))
			}
		}
		// Players often install on another drive, at the top level or under a games folder.
		for _, drive := range []string{"C", "D", "E", "F", "G"} {
			for _, dir := range []string{"", "Program Files (x86)", "Program Files", "Games", "Game", "游戏"} {
				roots = append(roots, filepath.Join(drive+`:\`, dir, "World of Warcraft"))
			}
		}
	}
	// The program placed inside the game folder (or one of its subfolders) finds it too.
	if exe, err := os.Executable(); err == nil {
		for dir := filepath.Dir(exe); ; dir = filepath.Dir(dir) {
			roots = append([]string{dir}, roots...)
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	for _, r := range roots {
		if p := filepath.Join(r, "WTF"); filepath.Base(r) == "_forever_" && isDir(p) {
			return p
		}
		for _, flavor := range []string{"_forever_", "_classic_era_", "_classic_"} {
			if p := filepath.Join(r, flavor, "WTF"); isDir(p) {
				return p
			}
		}
	}
	return ""
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func printSummary(res importer.Result) {
	name := map[model.Source]string{model.SourceAZDAQ: "AZDAQ 插件", model.SourceDungeonsForever: "DungeonsForever", model.SourceAuctionator: "Auctionator"}[res.Source]
	fmt.Printf("✓ %s (%s)\n", filepath.Base(res.File), name)
	type group struct {
		snaps, items int
		from, to     int64
	}
	groups := map[string]*group{}
	for _, s := range res.Snapshots {
		k := s.Market + " " + factionName(s.Faction)
		g := groups[k]
		if g == nil {
			g = &group{from: s.Time, to: s.Time}
			groups[k] = g
		}
		g.snaps++
		g.items += len(s.Items)
		g.from, g.to = min(g.from, s.Time), max(g.to, s.Time)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		g := groups[k]
		fmt.Printf("    %-34s %3d snapshots  %6d item prices  %s → %s\n", k, g.snaps, g.items, fmtTime(g.from), fmtTime(g.to))
	}
	for _, w := range res.Warnings {
		fmt.Printf("    ! %s\n", w)
	}
}

func printErrors(st uploader.Stats) {
	for _, e := range st.Errors {
		logf("  ✗ %s", e)
	}
}

func factionName(f model.Faction) string {
	return map[model.Faction]string{model.Alliance: "联盟", model.Horde: "部落", model.Neutral: "中立", model.Unknown: "阵营未知"}[f]
}

func fmtTime(t int64) string {
	return time.Unix(t, 0).In(time.FixedZone("UTC+8", 8*3600)).Format("01-02 15:04")
}

func logf(format string, a ...any) {
	fmt.Printf("%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "azdaq-import: "+msg)
	os.Exit(1)
}
