package cfshape

import "errors"

var ErrUnauthorized = errors.New("Cloudflare 请求失败（HTTP 401）")
var ErrTokenInactive = errors.New("API Token 已失效，请重新授权。")
