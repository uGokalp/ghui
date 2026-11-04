package main

import (
	"fmt"
	"io"
	"net/http"

	"github.com/egoist/mygo/ui"
)

// avatar is the picture at url, nil while it loads, which the first ask
// starts loading once for every tab.
func (w *Workspace) avatar(url string) *ui.Bitmap {
	if url == "" {
		return nil
	}
	if bmp, asked := w.avatars[url]; asked {
		return bmp
	}
	w.avatars[url] = nil
	w.bg.Go(func() {
		bmp, err := fetchAvatar(url)
		if err != nil {
			return
		}
		w.post(func() { w.avatars[url] = bmp })
	})
	return nil
}

func fetchAvatar(url string) (*ui.Bitmap, error) {
	resp, err := imageClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("avatar: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return ui.DecodeBitmap(data)
}
