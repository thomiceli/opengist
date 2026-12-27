package gist

import (
	"archive/zip"
	"bytes"
	"mime"
	"path"
	"strconv"

	"github.com/thomiceli/opengist/internal/db"
	"github.com/thomiceli/opengist/internal/web/context"
)

func RawFile(ctx *context.Context) error {
	gist := ctx.GetData("gist").(*db.Gist)
	file, err := gist.File(ctx.Param("revision"), ctx.Param("file"), false)
	if err != nil {
		return ctx.ErrorRes(500, "Error getting file content", err)
	}

	if file == nil {
		return ctx.NotFound("File not found")
	}

	if file.MimeType.IsSVG() {
		ctx.Response().Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	} else if file.MimeType.IsPDF() {
		ctx.Response().Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	}

	if file.MimeType.CanBeEmbedded() {
		ctx.Response().Header().Set("Content-Type", file.MimeType.Header())
	} else if file.MimeType.IsText() {
		ctx.Response().Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		ctx.Response().Header().Set("Content-Type", "application/octet-stream")
	}

	// The route param can still be percent-encoded, the URL path is always decoded.
	ctx.Response().Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": path.Base(ctx.Request().URL.Path)}))
	ctx.Response().Header().Set("Content-Length", strconv.Itoa(int(file.Size)))
	ctx.Response().Header().Set("X-Content-Type-Options", "nosniff")
	return ctx.PlainText(200, file.Content)
}

func DownloadFile(ctx *context.Context) error {
	gist := ctx.GetData("gist").(*db.Gist)
	file, err := gist.File(ctx.Param("revision"), ctx.Param("file"), false)
	if err != nil {
		return ctx.ErrorRes(500, "Error getting file content", err)
	}

	if file == nil {
		return ctx.NotFound("File not found")
	}

	// The detected type can be JavaScript: keep another origin from loading a
	// private file as a script with the owner's session cookie.
	if gist.Private == db.PrivateVisibility {
		ctx.Response().Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	}

	ctx.Response().Header().Set("Content-Type", file.MimeType.Header())
	// The route param can still be percent-encoded, the URL path is always decoded.
	ctx.Response().Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(ctx.Request().URL.Path)}))
	ctx.Response().Header().Set("Content-Length", strconv.Itoa(int(file.Size)))
	ctx.Response().Header().Set("X-Content-Type-Options", "nosniff")
	_, err = ctx.Response().Write([]byte(file.Content))
	if err != nil {
		return ctx.ErrorRes(500, "Error downloading the file", err)
	}

	return nil
}

func DownloadZip(ctx *context.Context) error {
	gist := ctx.GetData("gist").(*db.Gist)
	revision := ctx.Param("revision")

	files, _, err := gist.Files(revision, false)
	if err != nil {
		return ctx.ErrorRes(500, "Error fetching files from repository", err)
	}
	if len(files) == 0 {
		return ctx.NotFound("No files found in this revision")
	}

	zipFile := new(bytes.Buffer)

	zipWriter := zip.NewWriter(zipFile)

	for _, file := range files {
		fh := &zip.FileHeader{
			Name:   file.Filename,
			Method: zip.Deflate,
		}
		f, err := zipWriter.CreateHeader(fh)
		if err != nil {
			return ctx.ErrorRes(500, "Error adding a file the to the zip archive", err)
		}
		_, err = f.Write([]byte(file.Content))
		if err != nil {
			return ctx.ErrorRes(500, "Error adding file content the to the zip archive", err)
		}
	}
	err = zipWriter.Close()
	if err != nil {
		return ctx.ErrorRes(500, "Error closing the zip archive", err)
	}

	ctx.Response().Header().Set("Content-Type", "application/zip")
	ctx.Response().Header().Set("Content-Disposition", "attachment; filename="+gist.Identifier()+".zip")
	ctx.Response().Header().Set("Content-Length", strconv.Itoa(len(zipFile.Bytes())))

	_, _ = ctx.Response().Write(zipFile.Bytes())
	return nil
}
