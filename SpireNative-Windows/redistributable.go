package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	// This immutable URL is the x64 installer served by Microsoft's vc14 link.
	vcInstallerURL    = "https://download.visualstudio.microsoft.com/download/pr/abe25094-a33b-4d5d-8ada-f9e2e1bdd7a0/7ACA0477C32519E54D888102ECF02495C8C05F83D61858A73BF75958DDC29835/VC_redist.x64.exe"
	vcInstallerSHA256 = "7aca0477c32519e54d888102ecf02495c8c05f83d61858a73bf75958ddc29835"
	vcInstallerBytes  = 18863152
	vcHelpURL         = "https://learn.microsoft.com/zh-cn/cpp/windows/latest-supported-vc-redist/"
)

func copyVerifiedInstaller(dst io.Writer, src io.Reader, size int64, hash string) error {
	digest := sha256.New()
	count, err := io.Copy(io.MultiWriter(dst, digest), io.LimitReader(src, size+1))
	if err != nil {
		return err
	}
	if count != size || hex.EncodeToString(digest.Sum(nil)) != hash {
		return errors.New("微软运行库安装器的大小或 SHA-256 校验失败。")
	}
	return nil
}

func downloadVCInstaller(dir string) (string, error) {
	client := &http.Client{
		Timeout: 3 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Get(vcInstallerURL)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("微软下载服务返回 %s", response.Status)
	}
	path := filepath.Join(dir, "vc_redist.x64.exe")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	err = copyVerifiedInstaller(file, response.Body, vcInstallerBytes, vcInstallerSHA256)
	if err := errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
