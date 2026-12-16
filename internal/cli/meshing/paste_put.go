package meshing

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"

	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/imgpaste"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupPlumbing, build((*area).pastePutCommand)) }

// pasteKeep is how long an image attach carried for a role stays in its store.
const pasteKeep = 7 * 24 * time.Hour

// pastePutCommand is the far end of an attach that carries a pasted image (zmina attach <node>/<crew> <role> runs it
// through the node's address, a call of its own, one for each image): the image comes on stdin, goes into the crew's
// chat-files store for the role (the one Chat's attachments are kept in), and its path there is the one line on stdout.
// Hidden: nothing types it but attach.
func (a *area) pastePutCommand() *cobra.Command {
	var ext string

	var dispatcher bool

	c := &cobra.Command{
		Use:           "_paste-put [<role>] --ext <png|jpg|jpeg|gif|webp> [--dispatcher]",
		Hidden:        true,
		Args:          cobra.RangeArgs(0, 1),
		SilenceUsage:  true,
		SilenceErrors: false,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.OwnerHand("_paste-put"); err != nil {
				return err
			}

			var role string
			if len(args) == 1 {
				role = args[0]
			}

			if (role == "") != dispatcher {
				return errors.New("_paste-put takes a role, or --dispatcher")
			}

			data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), chat.MaxFileBytes+1))
			if err != nil {
				return err
			}

			path, err := a.pasteStore(role, ext, data)
			if err != nil {
				return err
			}

			fmt.Fprintln(a.Out, path)

			return nil
		},
	}

	c.Flags().StringVar(&ext, "ext", "", "the image's file extension: png, jpg, jpeg, gif or webp")
	c.Flags().BoolVar(&dispatcher, "dispatcher", false, "the crew's dispatcher, whatever its key")

	return c
}

// checkPasteImage is what an image that attach carries must be: some bytes, at most what Chat keeps of a file, and an
// image by what its first bytes say. The far end checks it so, and so does the near end before it sends anything.
func checkPasteImage(data []byte) error {
	switch {
	case len(data) == 0:
		return errors.New("no image came on stdin")
	case len(data) > chat.MaxFileBytes:
		return fmt.Errorf("image is over %d MiB", chat.MaxFileBytes>>20)
	case !strings.HasPrefix(http.DetectContentType(data), "image/"):
		return errors.New("the file is no image")
	}

	return nil
}

// pasteStore puts an image a terminal pasted into the chat-files store of role (the crew's dispatcher when role is "")
// and returns the path of the file there. The file is named by its content, so the same image sent again (a retry, the
// same screenshot pasted twice) is the same file; the role's pasted images older than pasteKeep (those the store marks
// as pasted, not every file named alike) are removed first.
func (a *area) pasteStore(role, ext string, data []byte) (string, error) {
	if ext == "" || imgpaste.ImageExt("."+ext) != "."+ext {
		return "", fmt.Errorf("an image of kind %q is not one attach carries (png, jpg, jpeg, gif, webp)", ext)
	}

	if err := checkPasteImage(data); err != nil {
		return "", err
	}

	id := imgpaste.Digest(ext, data)

	var path string

	err := a.WithState(func(s *shift.Shift) error {
		if role == "" {
			role = s.Crew.Dispatcher
		}

		if _, err := s.Role(role); err != nil {
			return err
		}

		// A role placed on another node reads its own node's files: an image kept here would be one it cannot open.
		if at := s.Crew.AwayNode(role); at != "" {
			return fmt.Errorf("%s runs on %s, not here: attach it there", role, at)
		}

		store := chat.FileStore{Dir: filepath.Join(s.Crew.StateDir(), "chat-files"), Role: role}
		// Failing to tidy up is no reason to lose the paste.
		_ = store.PrunePasted(s.Now().Add(-pasteKeep))

		meta, err := store.PutPasted(chat.Upload{ID: id, Name: chat.PastePrefix + id[:12] + "." + ext, Data: data})
		if err != nil {
			return err
		}

		_, path, err = store.Get(meta.ID)
		if err == nil {
			// Pasted again: it is as new as that, and not for the next tidy-up to remove.
			now := s.Now()
			_ = os.Chtimes(filepath.Dir(path), now, now)
		}

		return err
	})

	return path, err
}
