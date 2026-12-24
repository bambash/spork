package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// setupEngine is the engine of the models that Setup offers without a
// working engine of another kind.
const setupEngine = "basalt"

// maxRecommended is the most models that spork pull offers. It is the same
// number that Setup shows (MAX_PICKS in web/src/pages/setup/setupData.ts).
const maxRecommended = 4

// maxPickTries is the number of answers that a numbered list accepts before
// it stops without a download.
const maxPickTries = 3

// errNothingPicked says that the person stopped a numbered list. Nothing was
// downloaded, and the command ends with 0.
var errNothingPicked = errors.New("nothing was picked")

// catalogPick is one recommended model: a family and its first variant with a
// download source.
type catalogPick struct {
	family  apitypes.CatalogFamily
	variant apitypes.CatalogVariant
}

// recommendedPicks returns the models that Setup offers, in the order of the
// catalog. For each family, the first variant with a download source that runs
// on the setup engine is picked. A family without one is left out.
func recommendedPicks(catalog apitypes.Catalog) []catalogPick {
	var picks []catalogPick
	for _, fam := range catalog.Families {
		for _, v := range fam.Variants {
			if v.Download != nil && v.Engine == setupEngine {
				picks = append(picks, catalogPick{family: fam, variant: v})
				break
			}
		}
	}
	if len(picks) > maxRecommended {
		picks = picks[:maxRecommended]
	}
	return picks
}

// pickName is the name of a recommended model for people. It is the name that
// the download of the model shows, so that the list and the plan agree.
func pickName(p catalogPick) string {
	return strings.TrimSpace(plain(p.family.Name) + " " + plain(p.variant.Quant))
}

// pickFitWords returns the fit label of each catalog variant that has one, as
// the Models page writes it. A missing label is left out of the map.
func pickFitWords(ctx context.Context, api hubAPI) map[string]string {
	resp, err := bounded(ctx, api.CatalogFit)
	if err != nil {
		return nil
	}
	words := make(map[string]string, len(resp.Models))
	for _, e := range resp.Models {
		if e.Label != nil {
			words[e.Model] = fitText(fitLabelWords, string(*e.Label), runtime.GOOS, fitWord{text: "Not known"})
		}
	}
	return words
}

// printPicks prints the recommended models as a numbered list. A model with no
// fit label shows a dash. free is the free space of the main folder, or nil
// when it is not known: a model larger than it says so.
func printPicks(out io.Writer, picks []catalogPick, fit map[string]string, free *int64) {
	fmt.Fprintln(out, "Recommended models:")
	fmt.Fprintln(out)
	tw := newTable(out)
	for i, p := range picks {
		fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\t%s\n", i+1, pickName(p),
			bytesText(p.variant.Download.SizeBytes), dashIfEmpty(fit[p.variant.ID]), pickSpaceWords(p, free))
	}
	tw.Flush()
	fmt.Fprintln(out)
}

// pickSpaceWords says that a model is larger than the free space, in the words
// of Setup. It is empty for a model that fits, and when the free space is not
// known.
func pickSpaceWords(p catalogPick, free *int64) string {
	size := p.variant.Download.SizeBytes
	if free == nil || size <= *free {
		return ""
	}
	return fmt.Sprintf("Needs %s. The disk has %s free.", bytesText(size), bytesText(*free))
}

// printChoices prints the choices of a repository as a numbered list, with the
// label, the ID and the size of each.
func printChoices(out io.Writer, repo apitypes.HubRepo) {
	fmt.Fprintf(out, "Choices of %s:\n", plain(repo.ID))
	fmt.Fprintln(out)
	tw := newTable(out)
	for i, c := range repo.Choices {
		fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\n", i+1, choiceLabel(c), plain(c.ID), sizeOrUnknown(c.SizeBytes))
	}
	tw.Flush()
	fmt.Fprintln(out)
}

// readAnswer prints the question and returns the line that the person types,
// without the spaces around it. The end of the input is an empty answer. Two
// questions of one command share the reader, because it reads ahead.
func readAnswer(in *bufio.Reader, out io.Writer, question string) string {
	fmt.Fprint(out, question)
	line, _ := in.ReadString('\n')
	return strings.TrimSpace(line)
}

// pickNumber asks for a number from 1 to n and returns it. Enter, the end of
// the input, and maxPickTries answers that are not a number from 1 to n, all
// return false, and start no download.
func pickNumber(in *bufio.Reader, out io.Writer, n int) (int, bool) {
	for try := 0; try < maxPickTries; try++ {
		answer := readAnswer(in, out, "Type a number, or press Enter to stop: ")
		if answer == "" {
			return 0, false
		}
		if k, err := strconv.Atoi(answer); err == nil && k >= 1 && k <= n {
			return k, true
		}
		fmt.Fprintf(out, "Type a number from 1 to %d.\n", n)
	}
	return 0, false
}

// pickRecommended lists the recommended models and returns the one that the
// person picks. It asks the catalog of the daemon, and the fit labels of the
// catalog. A failed fit read leaves the labels out and does not stop the list.
func (r *pullRun) pickRecommended(ctx context.Context) (pullTarget, error) {
	// A daemon that cannot download (demo mode) refuses here, before the list.
	// The same read happens again for the plan, after the pick.
	storage, err := bounded(ctx, r.api.LibraryStorage)
	if err != nil {
		return pullTarget{}, hubError(err)
	}
	free, _ := mainFolderFree(storage)
	catalog, err := bounded(ctx, r.api.Catalog)
	if err != nil {
		return pullTarget{}, hubError(err)
	}
	picks := recommendedPicks(catalog)
	if len(picks) == 0 {
		return pullTarget{}, serveError{exit: exitNotFound, code: apitypes.CodeModelNotFound,
			message: "The catalog has no recommended model. Pass a name of the catalog, or a repository as owner/name."}
	}
	printPicks(r.result, picks, pickFitWords(ctx, r.api), free)
	n, ok := pickNumber(r.reader, r.result, len(picks))
	if !ok {
		return pullTarget{}, errNothingPicked
	}
	p := picks[n-1]
	return catalogPullTarget(p.family, p.variant), nil
}

// chooseChoice lists the choices of a repository and returns the one that the
// person picks. It is used only in a terminal, without --yes.
func (r *pullRun) chooseChoice(repo apitypes.HubRepo) (apitypes.HubChoice, error) {
	printChoices(r.result, repo)
	n, ok := pickNumber(r.reader, r.result, len(repo.Choices))
	if !ok {
		return apitypes.HubChoice{}, errNothingPicked
	}
	return repo.Choices[n-1], nil
}
