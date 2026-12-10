package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var extensions = []string{".pdf", ".docx", ".xlsx", ".pptx", ".txt", ".csv", ".png", ".jpg", ".jpeg", ".webp", ".mp4", ".mp3", ".zip"}
var activeExtensions = []string{".exe", ".dll", ".com", ".msi", ".scr", ".bat", ".cmd", ".ps1", ".sh", ".js", ".jse", ".vbs", ".jar", ".hta", ".html", ".htm", ".svg", ".lnk", ".desktop", ".docm", ".xlsm", ".pptm"}
var errFormat = errors.New("invalid or unsupported file format")
var errThreat = errors.New("threat detected")

func validFilename(name string) bool {
	if len(name) < 3 || len(name) > 255 || !utf8.ValidString(name) || name != strings.TrimSpace(name) ||
		strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\:") ||
		strings.ContainsFunc(name, func(c rune) bool {
			return unicode.IsControl(c) || (unicode.Is(unicode.Cf, c) && c != '\u200d' && c != '\u200c')
		}) {
		return false
	}
	parts := strings.Split(strings.ToLower(name), ".")
	if len(parts) < 2 || !slices.Contains(extensions, "."+parts[len(parts)-1]) {
		return false
	}
	for _, part := range parts[1 : len(parts)-1] {
		if slices.Contains(activeExtensions, "."+part) {
			return false
		}
	}
	return true
}

func checkFormat(filename, name string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(file, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	head = head[:n]
	detected, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".mp4":
		return checkMP4(file)
	case ".txt", ".csv":
		if detected != "text/plain" {
			return errFormat
		}
		if _, err = file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		scanner := bufio.NewReader(file)
		for {
			char, size, err := scanner.ReadRune()
			if err == io.EOF {
				return nil
			}
			if err != nil || char == 0 || (char == utf8.RuneError && size == 1) {
				return errFormat
			}
		}
	case ".zip", ".docx", ".xlsx", ".pptx":
		if detected != "application/zip" {
			return errFormat
		}
		return checkArchive(filename, ext)
	}
	format := map[string]string{
		".pdf": "application/pdf", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
		".webp": "image/webp", ".mp3": "audio/mpeg",
	}
	if ext == ".mp3" && len(head) > 3 && head[0] == 0xff && head[1]&0xe0 == 0xe0 && head[1]&0x06 == 0x02 && head[1]&0x18 != 0x08 {
		return nil // MPEG Layer III may start with a frame instead of an ID3 tag.
	}
	if format[ext] != detected || format[ext] == "" {
		return errFormat
	}
	return nil
}

// Read the end record before archive/zip allocates an object for every central-directory entry.
func boundedZIP(filename string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	tail := make([]byte, min(info.Size(), 22+65535))
	if _, err := file.ReadAt(tail, info.Size()-int64(len(tail))); err != nil {
		return err
	}
	for i := len(tail) - 22; i >= 0; i-- {
		end := tail[i:]
		if !bytes.HasPrefix(end, []byte{'P', 'K', 5, 6}) ||
			int(binary.LittleEndian.Uint16(end[20:])) != len(end)-22 {
			continue
		}
		count := binary.LittleEndian.Uint16(end[10:])
		size := int64(binary.LittleEndian.Uint32(end[12:]))
		offset := int64(binary.LittleEndian.Uint32(end[16:]))
		if binary.LittleEndian.Uint32(end[4:]) != 0 ||
			binary.LittleEndian.Uint16(end[8:]) != count || count > 3000 ||
			size > 2<<20 || offset+size != info.Size()-int64(len(tail)-i) {
			return errFormat
		}
		// archive/zip reads to the end of the central directory even if the count is underdeclared.
		directory := make([]byte, size)
		if _, err := file.ReadAt(directory, offset); err != nil {
			return err
		}
		for expected := 0; expected < int(count); expected++ {
			if len(directory) < 46 || !bytes.HasPrefix(directory, []byte{'P', 'K', 1, 2}) {
				return errFormat
			}
			length := 46 + int(binary.LittleEndian.Uint16(directory[28:])) +
				int(binary.LittleEndian.Uint16(directory[30:])) + int(binary.LittleEndian.Uint16(directory[32:]))
			if length > len(directory) {
				return errFormat
			}
			directory = directory[length:]
		}
		if len(directory) != 0 {
			return errFormat
		}
		return nil
	}
	return errFormat
}

func checkArchive(filename, ext string) error {
	if err := boundedZIP(filename); err != nil {
		return err
	}
	archive, err := zip.OpenReader(filename)
	if err != nil {
		return errFormat
	}
	defer archive.Close()
	if len(archive.File) > 3000 {
		return errFormat
	}
	var total uint64
	contentTypes, mainPart := false, false
	required := map[string]string{".docx": "word/document.xml", ".xlsx": "xl/workbook.xml", ".pptx": "ppt/presentation.xml"}[ext]
	for _, item := range archive.File {
		name := strings.ToLower(item.Name)
		clean := strings.TrimSuffix(name, "/")
		if clean == "" || path.Clean(clean) != clean || strings.HasPrefix(clean, "/") ||
			clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(clean, "\\:\x00") ||
			item.Mode()&os.ModeSymlink != 0 || item.Flags&1 != 0 || (item.Method != zip.Store && item.Method != zip.Deflate) {
			return errFormat
		}
		if slices.Contains(activeExtensions, path.Ext(name)) || strings.HasSuffix(name, "vbaproject.bin") {
			return errFormat
		}
		if item.UncompressedSize64 > (180<<20)-total {
			return errFormat
		}
		total += item.UncompressedSize64
		if required == "" {
			continue
		}
		if item.Name == required {
			mainPart = true
		}
		if item.Name == "[Content_Types].xml" {
			if item.UncompressedSize64 > 256<<10 {
				return errFormat
			}
			reader, err := item.Open()
			if err != nil {
				return errFormat
			}
			data, err := io.ReadAll(io.LimitReader(reader, (256<<10)+1))
			reader.Close()
			if err != nil || len(data) > 256<<10 {
				return errFormat
			}
			types := bytes.ToLower(data)
			if bytes.Contains(types, []byte("macroenabled")) {
				return errFormat
			}
			expected := map[string]string{
				".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml",
				".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml",
				".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml",
			}[ext]
			contentTypes = bytes.Contains(types, []byte(expected))
		}
	}
	if required != "" && (!contentTypes || !mainPart) {
		return errFormat
	}
	return nil
}

func openScanner(ctx context.Context, address string) (net.Conn, func(), error) {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	network := "tcp"
	if strings.HasPrefix(address, "/") {
		network = "unix"
	}
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	return conn, func() { stop(); _ = conn.Close() }, nil
}

func scannerPing(ctx context.Context, address string) error {
	conn, closeConn, err := openScanner(ctx, address)
	if err != nil {
		return err
	}
	defer closeConn()
	if _, err = io.WriteString(conn, "zPING\x00"); err != nil {
		return err
	}
	reply, err := bufio.NewReaderSize(conn, 256).ReadSlice(0)
	if err != nil || string(reply) != "PONG\x00" {
		return errors.New("scanner unavailable")
	}
	return nil
}

func scanFile(ctx context.Context, address, filename string) error {
	conn, closeConn, err := openScanner(ctx, address)
	if err != nil {
		return err
	}
	defer closeConn()
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err = io.WriteString(conn, "zINSTREAM\x00"); err != nil {
		return err
	}
	data := make([]byte, (64<<10)+4)
	for {
		n, readErr := file.Read(data[4:])
		if n > 0 {
			binary.BigEndian.PutUint32(data[:4], uint32(n))
			if _, err := conn.Write(data[:n+4]); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	clear(data[:4])
	if _, err := conn.Write(data[:4]); err != nil {
		return err
	}
	reply, err := bufio.NewReaderSize(conn, 4096).ReadSlice(0)
	if err != nil {
		return err
	}
	if bytes.HasSuffix(reply, []byte(" FOUND\x00")) {
		return errThreat
	}
	if !bytes.Equal(reply, []byte("stream: OK\x00")) {
		return errors.New("scanner did not confirm full coverage")
	}
	return nil
}

// Inspect container framing without loading media data or invoking a codec.
func checkMP4(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	length := info.Size()
	var header [16]byte
	var brand, movie, media bool
	offset := int64(0)
	for boxes := 0; offset < length && boxes < 16_384; boxes++ {
		if _, err := file.ReadAt(header[:8], offset); err != nil {
			return errFormat
		}
		size := uint64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:8])
		headerSize := int64(8)
		switch size {
		case 0:
			size = uint64(length - offset)
		case 1:
			if _, err := file.ReadAt(header[8:], offset+8); err != nil {
				return errFormat
			}
			size = binary.BigEndian.Uint64(header[8:])
			headerSize = 16
		}
		if size < uint64(headerSize) || size > uint64(length-offset) {
			return errFormat
		}
		payload := int64(size) - headerSize
		switch kind {
		case "ftyp":
			if brand || movie || media || payload < 8 || payload > 4096 || payload%4 != 0 {
				return errFormat
			}
			brands := make([]byte, payload)
			if _, err := file.ReadAt(brands, offset+headerSize); err != nil {
				return errFormat
			}
			for index := 0; index < len(brands); index += 4 {
				if index == 4 { // Minor version, not a compatible brand.
					continue
				}
				switch string(brands[index : index+4]) {
				case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "iso8", "iso9", "mp41", "mp42",
					"avc1", "hvc1", "hev1", "M4V ", "MSNV", "dash", "cmfc", "cmfs", "f4v ", "F4V ":
					brand = true
				}
			}
			if !brand {
				return errFormat
			}
		case "moov":
			movie = payload >= 8
		case "mdat":
			media = media || payload > 0
		}
		offset += int64(size)
	}
	if offset != length || !brand || !movie || !media {
		return errFormat
	}
	return nil
}
