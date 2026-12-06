package httpapi

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/workspace"
)

const avatarMIMEPrefix = "data:image/"

// IsImageAvatar reports whether value is a fully decoded supported upload.
func IsImageAvatar(value string) bool {
	return validateAvatarBytes(value, true) == nil
}

// ValidateAvatar accepts empty, built-in cat presets, legacy built-in choices
// (for old profiles) and verified PNG/JPEG uploads. New profiles must
// additionally use ValidateNewAvatar so legacy emoji cannot be introduced again.
func ValidateAvatar(value string) error {
	if value == "" || workspace.IsCatAvatar(value) || workspace.IsLegacyAvatarChoice(value) {
		return nil
	}
	return validateAvatarBytes(value, true)
}

// ValidateNewAvatar rejects legacy emoji choices on create while allowing
// built-in cat presets or verified PNG/JPEG uploads.
func ValidateNewAvatar(value string) error {
	if value == "" || workspace.IsCatAvatar(value) {
		return nil
	}
	if workspace.IsLegacyAvatarChoice(value) {
		return errors.New("avatar must be a built-in cat preset or an uploaded PNG or JPEG image")
	}
	return validateAvatarBytes(value, true)
}

type avatarFormat struct {
	mime   string
	width  int
	height int
}

func validateAvatarBytes(value string, mustDecode bool) error {
	if !strings.HasPrefix(value, avatarMIMEPrefix) {
		return errors.New("avatar must be a local uploaded image data URI")
	}
	header, encoded, ok := strings.Cut(strings.TrimPrefix(value, avatarMIMEPrefix), ",")
	if !ok {
		return errors.New("avatar data URI is malformed")
	}
	mime, encoding, ok := strings.Cut(header, ";")
	if !ok || !strings.EqualFold(encoding, "base64") {
		return errors.New("avatar data URI must use base64")
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	if mime != "png" && mime != "jpeg" {
		return errors.New("avatar must be PNG or JPEG")
	}
	encoded = strings.TrimSpace(encoded)
	if encoded == "" || strings.ContainsAny(encoded, " \t\r\n") {
		return errors.New("avatar base64 is invalid")
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > workspace.MaxAvatarBytes+2 {
		return fmt.Errorf("avatar exceeds %d bytes", workspace.MaxAvatarBytes)
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) == 0 {
		return errors.New("avatar base64 is invalid")
	}
	if len(data) > workspace.MaxAvatarBytes {
		return fmt.Errorf("avatar exceeds %d bytes", workspace.MaxAvatarBytes)
	}
	format, err := inspectAvatar(mime, data, mustDecode)
	if err != nil {
		return err
	}
	if format.width < 1 || format.height < 1 || format.width > workspace.MaxAvatarSide || format.height > workspace.MaxAvatarSide || format.width*format.height > workspace.MaxAvatarPixels {
		return fmt.Errorf("avatar dimensions must be within %dx%d", workspace.MaxAvatarSide, workspace.MaxAvatarSide)
	}
	return nil
}

func inspectAvatar(declared string, data []byte, decode bool) (avatarFormat, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return avatarFormat{}, errors.New("avatar image data is invalid")
	}
	if format != declared {
		return avatarFormat{}, errors.New("avatar data does not match its declared image type")
	}
	if config.Width < 1 || config.Height < 1 || config.Width > workspace.MaxAvatarSide || config.Height > workspace.MaxAvatarSide || config.Width*config.Height > workspace.MaxAvatarPixels {
		return avatarFormat{}, fmt.Errorf("avatar dimensions must be within %dx%d", workspace.MaxAvatarSide, workspace.MaxAvatarSide)
	}
	if decode {
		decoded, actual, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return avatarFormat{}, errors.New("avatar image is incomplete or corrupt")
		}
		if actual != declared {
			return avatarFormat{}, errors.New("avatar data does not match its declared image type")
		}
		bounds := decoded.Bounds()
		if bounds.Dx() != config.Width || bounds.Dy() != config.Height {
			return avatarFormat{}, errors.New("avatar dimensions changed while decoding")
		}
	}
	return avatarFormat{mime: declared, width: config.Width, height: config.Height}, nil
}
