package daemon

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

func prepareChatImages(profile string, paths []string) ([]string, func(), error) {
	if len(paths) == 0 {
		return nil, func() {}, nil
	}
	if len(paths) > 4 {
		return nil, nil, errors.New("attach at most four images")
	}
	parent := filepath.Join(profile, "chat-attachments")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, nil, err
	}
	directory, err := os.MkdirTemp(parent, "turn-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(directory) }
	var result []string
	for _, source := range paths {
		if !filepath.IsAbs(source) {
			cleanup()
			return nil, nil, errors.New("choose an absolute attachment path")
		}
		info, err := os.Stat(source)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
			cleanup()
			return nil, nil, errors.New("image is missing or exceeds 8 MiB")
		}
		file, err := os.Open(source)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		contents, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
		file.Close()
		if err != nil || len(contents) > 8<<20 {
			cleanup()
			return nil, nil, errors.New("unable to read image")
		}
		extension := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}[http.DetectContentType(contents)]
		if extension == "" {
			cleanup()
			return nil, nil, errors.New("choose PNG, JPEG, GIF or WebP")
		}
		dest, err := os.CreateTemp(directory, "image-*"+extension)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		_, err = dest.Write(contents)
		err = errors.Join(err, dest.Close())
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		result = append(result, dest.Name())
	}
	return result, cleanup, nil
}
