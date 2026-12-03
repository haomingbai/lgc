package captcha

import "errors"

var (
	errEmpty       = errors.New("answer is empty")
	errMultiline   = errors.New("answer contains multiple lines")
	errInnerSpace  = errors.New("answer contains internal whitespace")
	errControl     = errors.New("answer contains control characters")
	errInvalidUTF8 = errors.New("answer is not valid UTF-8")
	errTooLong     = errors.New("answer exceeds the configured bound")
)
