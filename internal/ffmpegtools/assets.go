package ffmpegtools

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"
)

type asset struct {
	url    string
	root   string // Top-level directory inside the upstream archive.
	sha256 string
	bytes  int64
	zip    bool
}

type source struct {
	cacheKey  string
	zip       bool
	findAsset func(context.Context, *http.Client) (asset, error)
}

func exeSuffix(zipped bool) string {
	if zipped {
		return ".exe"
	}
	return ""
}

func platformSource() (source, error) {
	return platformVariant("lgpl")
}

func platformVariant(variant string) (source, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return githubSource("ffmpeg-master-latest-linux64-"+variant, false), nil
	case "windows/amd64":
		return githubSource("ffmpeg-master-latest-win64-"+variant, true), nil
	default:
		return source{}, fmt.Errorf("автозагрузка FFmpeg недоступна на %s/%s; установите ffmpeg и ffprobe и добавьте их в PATH",
			runtime.GOOS, runtime.GOARCH)
	}
}

const releaseAPI = "https://api.github.com/repos/FFmpeg-Builds/FFmpeg-Builds/releases"

func githubSource(root string, zipped bool) source {
	return source{
		cacheKey: root,
		zip:      zipped,
		findAsset: func(ctx context.Context, client *http.Client) (asset, error) {
			// Daily versioned builds are eventually deleted. Discover the
			// asset ID and digest at install time, then download that exact
			// asset instead of the mutable /latest/download alias.
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseAPI+"/tags/latest", nil)
			if err != nil {
				return asset{}, err
			}
			req.Header.Set("Accept", "application/vnd.github+json")
			resp, err := client.Do(req)
			if err != nil {
				return asset{}, fmt.Errorf("запрос сведений о сборке FFmpeg: %w", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return asset{}, fmt.Errorf("GitHub вернул HTTP %d при поиске сборки FFmpeg", resp.StatusCode)
			}
			return readReleaseAsset(resp.Body, root, zipped)
		},
	}
}

func readReleaseAsset(r io.Reader, root string, zipped bool) (asset, error) {
	const maxMetadata = 512 << 10
	data, err := io.ReadAll(io.LimitReader(r, maxMetadata+1))
	if err != nil {
		return asset{}, err
	}
	if len(data) > maxMetadata {
		return asset{}, errors.New("метаданные сборки FFmpeg слишком велики")
	}
	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			ID     int64
			Name   string
			Size   int64
			State  string
			Digest string
		}
	}
	if err := json.Unmarshal(data, &release); err != nil {
		return asset{}, fmt.Errorf("метаданные сборки FFmpeg: %w", err)
	}
	ext := ".tar.xz"
	if zipped {
		ext = ".zip"
	}
	if release.TagName == "latest" {
		for _, item := range release.Assets {
			if item.Name != root+ext || item.State != "uploaded" {
				continue
			}
			value, hasPrefix := strings.CutPrefix(item.Digest, "sha256:")
			sum, err := hex.DecodeString(value)
			if !hasPrefix || err != nil || len(sum) != 32 ||
				item.ID <= 0 || item.Size <= 0 || item.Size > 512<<20 {
				return asset{}, errors.New("в метаданных архива FFmpeg указан некорректный размер или SHA-256")
			}
			return asset{
				url:  fmt.Sprintf("%s/assets/%d", releaseAPI, item.ID),
				root: root, sha256: hex.EncodeToString(sum), bytes: item.Size, zip: zipped,
			}, nil
		}
	}
	return asset{}, errors.New("подходящий архив FFmpeg не найден в релизе")
}
