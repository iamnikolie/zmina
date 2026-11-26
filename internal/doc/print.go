package doc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Printer is the program that turns a page into a PDF.
type Printer struct {
	// Kind is chrome or weasyprint.
	Kind string
	Path string
}

// minChrome is the first Chrome that prints the page's running footer (margin boxes).
const minChrome = 131

// chromeNames are the names a Chrome-like browser goes by on a PATH.
var chromeNames = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
	"chrome-headless-shell", "chrome", "microsoft-edge"}

var chromeApps = []string{
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	"/Applications/Chromium.app/Contents/MacOS/Chromium",
	"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
}

// lookPath and stat are replaced by tests.
var (
	lookPath = exec.LookPath
	statFile = os.Stat
)

// FindPrinter is the program PDFs are printed with: $ZMINA_CHROME, a Chrome on the PATH or in the usual app place,
// else WeasyPrint. The error names what to install.
func FindPrinter() (Printer, error) {
	if p := os.Getenv("ZMINA_CHROME"); p != "" {
		if _, err := statFile(p); err != nil {
			return Printer{}, fmt.Errorf("$ZMINA_CHROME %s: %w", p, err)
		}

		return Printer{Kind: "chrome", Path: p}, nil
	}

	for _, n := range chromeNames {
		if p, err := lookPath(n); err == nil {
			return Printer{Kind: "chrome", Path: p}, nil
		}
	}

	if runtime.GOOS == "darwin" {
		for _, p := range chromeApps {
			if _, err := statFile(p); err == nil {
				return Printer{Kind: "chrome", Path: p}, nil
			}
		}
	}

	if p, err := lookPath("weasyprint"); err == nil {
		return Printer{Kind: "weasyprint", Path: p}, nil
	}

	return Printer{}, errors.New("no program to print a PDF with: install Google Chrome or Chromium (131 or later; " +
		"on a server chrome-headless-shell is enough), or WeasyPrint, or point $ZMINA_CHROME at a Chrome")
}

var chromeVersionRe = regexp.MustCompile(`(\d+)\.\d+\.\d+`)

// ChromeMajor is the major version of a Chrome; 0 when it does not say.
func ChromeMajor(ctx context.Context, path string) int {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return 0
	}

	g := chromeVersionRe.FindSubmatch(out)
	if g == nil {
		return 0
	}

	n, _ := strconv.Atoi(string(g[1]))

	return n
}

// PrintPDF prints the page to out. The page is written to a directory of its own, which is removed after.
func (p Printer) PrintPDF(ctx context.Context, page, out string) error {
	dir, err := os.MkdirTemp("", "zmina-doc-")
	if err != nil {
		return err
	}

	defer func() { _ = os.RemoveAll(dir) }()

	src := filepath.Join(dir, "page.html")
	if err := os.WriteFile(src, []byte(page), 0o600); err != nil {
		return err
	}

	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	var cmd *exec.Cmd

	switch p.Kind {
	case "weasyprint":
		cmd = exec.CommandContext(ctx, p.Path, "--quiet", src, abs)
	default:
		if v := ChromeMajor(ctx, p.Path); v > 0 && v < minChrome {
			return fmt.Errorf("%s is Chrome %d; the page's footer needs %d or later", p.Path, v, minChrome)
		}

		args := []string{"--headless", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
			"--disable-extensions", "--user-data-dir=" + filepath.Join(dir, "profile"), "--no-pdf-header-footer",
			"--virtual-time-budget=10000", "--run-all-compositor-stages-before-draw", "--print-to-pdf=" + abs}
		if os.Geteuid() == 0 {
			// Chrome will not start its sandbox as root (a container): the page is zmina's own, with no script.
			args = append(args, "--no-sandbox")
		}

		cmd = exec.CommandContext(ctx, p.Path, append(args, "file://"+src)...)
	}

	var stderr bytes.Buffer

	cmd.Stderr = &stderr
	_ = os.Remove(abs)

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(p.Path), err, lastLines(stderr.String(), 3))
	}

	if st, err := os.Stat(abs); err != nil || st.Size() == 0 {
		return fmt.Errorf("%s printed no PDF: %s", filepath.Base(p.Path), lastLines(stderr.String(), 3))
	}

	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return strings.Join(lines, " / ")
}

// Preview is the pictures of a PDF's pages.
type Preview struct {
	Pages []string
	Sheet string
	// Tool is the program that drew them.
	Tool string
}

// PreviewPDF draws every page of pdf as a PNG into dir (p-1.png, …) and puts them side by side on one sheet.png,
// four to a row. It uses pdftoppm (poppler) or mutool, whichever is installed.
func PreviewPDF(ctx context.Context, pdf, dir string, dpi int) (Preview, error) {
	if dpi <= 0 {
		dpi = 70
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Preview{}, err
	}

	old, _ := filepath.Glob(filepath.Join(dir, "p-*.png"))
	for _, f := range old {
		_ = os.Remove(f)
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var (
		tool string
		cmd  *exec.Cmd
	)

	if p, err := lookPath("pdftoppm"); err == nil {
		tool = "pdftoppm"
		cmd = exec.CommandContext(ctx, p, "-png", "-r", strconv.Itoa(dpi), pdf, filepath.Join(dir, "p"))
	} else if p, err := lookPath("mutool"); err == nil {
		tool = "mutool"
		cmd = exec.CommandContext(ctx, p, "draw", "-q", "-r", strconv.Itoa(dpi), "-o", filepath.Join(dir, "p-%d.png"), pdf)
	} else {
		return Preview{}, errors.New("no program to draw PDF pages with: install poppler (pdftoppm) or mupdf (mutool)")
	}

	if out, err := cmd.CombinedOutput(); err != nil {
		return Preview{}, fmt.Errorf("%s: %w: %s", tool, err, lastLines(string(out), 3))
	}

	pages, _ := filepath.Glob(filepath.Join(dir, "p-*.png"))
	sort.Slice(pages, func(i, j int) bool { return pageNum(pages[i]) < pageNum(pages[j]) })

	if len(pages) == 0 {
		return Preview{}, fmt.Errorf("%s drew no page of %s", tool, pdf)
	}

	sheet := filepath.Join(dir, "sheet.png")
	if err := contactSheet(pages, sheet, 4); err != nil {
		return Preview{}, err
	}

	return Preview{Pages: pages, Sheet: sheet, Tool: tool}, nil
}

var pageNumRe = regexp.MustCompile(`p-0*(\d+)\.png$`)

func pageNum(path string) int {
	g := pageNumRe.FindStringSubmatch(path)
	if g == nil {
		return 0
	}

	n, _ := strconv.Atoi(g[1])

	return n
}

// contactSheet puts the pages on one picture, perRow to a row, on grey with a gap, so their fill and breaks are
// seen at one look.
func contactSheet(pages []string, out string, perRow int) error {
	var imgs []image.Image

	cellW, cellH := 0, 0

	for _, p := range pages {
		f, err := os.Open(p)
		if err != nil {
			return err
		}

		img, err := png.Decode(f)
		_ = f.Close()

		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}

		imgs = append(imgs, img)
		cellW = max(cellW, img.Bounds().Dx())
		cellH = max(cellH, img.Bounds().Dy())
	}

	const gap = 16

	cols := min(perRow, len(imgs))
	rows := (len(imgs) + perRow - 1) / perRow
	sheet := image.NewRGBA(image.Rect(0, 0, cols*cellW+(cols+1)*gap, rows*cellH+(rows+1)*gap))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{C: color.RGBA{R: 0xd5, G: 0xd8, B: 0xdd, A: 0xff}}, image.Point{}, draw.Src)

	for i, img := range imgs {
		x := gap + (i%perRow)*(cellW+gap)
		y := gap + (i/perRow)*(cellH+gap)
		draw.Draw(sheet, image.Rect(x, y, x+img.Bounds().Dx(), y+img.Bounds().Dy()), img, img.Bounds().Min, draw.Src)
	}

	f, err := os.Create(out)
	if err != nil {
		return err
	}

	if err := png.Encode(f, sheet); err != nil {
		_ = f.Close()

		return err
	}

	return f.Close()
}
