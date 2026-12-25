//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// WebView2Loader.dll finds and starts the WebView2 runtime, which the app
// uses to show claude.ai's usage page. The runtime comes with Windows, but
// the loader does not: every program brings its own. It is not kept in this
// repository but taken from Microsoft's package on NuGet, always the same
// version, and used only when it is exactly the file expected.
//
// To change the version, put the new package's hash and those of the
// runtimes/win-*/native/WebView2Loader.dll in it here, after checking that
// the DLLs are signed by Microsoft.
const (
	loaderName        = "WebView2Loader.dll"
	loaderVersion     = "1.0.2903.40"
	loaderPackageURL  = "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/" + loaderVersion + "/microsoft.web.webview2." + loaderVersion + ".nupkg"
	loaderPackageHash = "ef128016dd1e51c59178c827ed5b8aa3322c57afa8675d930f8109505542ad74"
	loaderPackageMax  = 64 << 20
)

// loaderFiles has, by GOARCH, the DLL's directory in the package and its
// SHA-256.
var loaderFiles = map[string]struct{ dir, hash string }{
	"amd64": {"win-x64", "462b36fd1be6ca9f7563466a89e57c41ef4a4def3e0a84fa885d203aea4a3aaf"},
	"386":   {"win-x86", "6f59ad578fde1f65c44b6935dab0901f014b5268e056b930fb34c0919f1bf4b9"},
	"arm64": {"win-arm64", "cb561ae4537e39bba5dd8af1f648f189d9562b1003fd110a9e889ace527fb4e8"},
}

// installLoader puts the loader for goarch in dir, unless it is there
// already.
func installLoader(dir, goarch string) error {
	want, ok := loaderFiles[goarch]
	if !ok {
		return fmt.Errorf("there is no %s for %s", loaderName, goarch)
	}
	dest := filepath.Join(dir, loaderName)
	if data, err := os.ReadFile(dest); err == nil && hashOf(data) == want.hash {
		return nil
	}
	fmt.Println("==> downloading", loaderPackageURL)
	pkg, err := download(loaderPackageURL)
	if err != nil {
		return err
	}
	if got := hashOf(pkg); got != loaderPackageHash {
		return fmt.Errorf("the package is not the one expected: its SHA-256 is %s", got)
	}
	data, err := fromZip(pkg, "runtimes/"+want.dir+"/native/"+loaderName)
	if err != nil {
		return err
	}
	if got := hashOf(data); got != want.hash {
		return fmt.Errorf("%s is not the one expected: its SHA-256 is %s", loaderName, got)
	}
	tmp, err := os.CreateTemp(dir, ".claude-usage-visualizer-*.dll")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = replace(tmp.Name(), dest)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	fmt.Println("==> installed", dest)
	return nil
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func download(url string) ([]byte, error) {
	client := http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, loaderPackageMax))
}

// fromZip returns the file called name in the zip archive data, which a
// NuGet package is.
func fromZip(data []byte, name string) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	f, err := z.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
