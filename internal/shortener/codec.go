// Package shortener 提供 base62 编解码与自增短码生成器。
package shortener

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
)

// base62 字符集：数字 + 大写字母 + 小写字母。
const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// ErrInvalidChar 表示短码中含有 base62 字符集之外的字符。
var ErrInvalidChar = errors.New("shortener: invalid base62 character")

// ErrOverflow 表示解码结果超出 int64 表示范围。
var ErrOverflow = errors.New("shortener: base62 value overflows int64")

var decodeTable [128]int

func init() {
	for i := range decodeTable {
		decodeTable[i] = -1
	}
	for i := 0; i < len(alphabet); i++ {
		decodeTable[alphabet[i]] = i
	}
}

// EncodeBase62 将非负整数编码为 base62 字符串；0 编码为 "0"。
func EncodeBase62(id int64) string {
	if id <= 0 {
		return "0"
	}
	var buf [16]byte // 62^10 < 2^63 < 62^11，11 位足够
	i := len(buf)
	for id > 0 {
		i--
		buf[i] = alphabet[id%62]
		id /= 62
	}
	return string(buf[i:])
}

// DecodeBase62 将 base62 字符串解码回整数；非法字符或溢出返回错误。
func DecodeBase62(code string) (int64, error) {
	if code == "" {
		return 0, ErrInvalidChar
	}
	var id int64
	for i := 0; i < len(code); i++ {
		c := code[i]
		if c >= 128 || decodeTable[c] < 0 {
			return 0, fmt.Errorf("%w: %q", ErrInvalidChar, string(c))
		}
		if id > (math.MaxInt64-int64(decodeTable[c]))/62 {
			return 0, ErrOverflow
		}
		id = id*62 + int64(decodeTable[c])
	}
	return id, nil
}

// PadLeft 在短码不足 minLen 时用 '0' 左填充。
func PadLeft(code string, minLen int) string {
	if len(code) >= minLen {
		return code
	}
	return strings.Repeat("0", minLen-len(code)) + code
}

// Generator 基于原子自增计数器生成唯一短码。
type Generator struct {
	counter atomic.Int64
	minLen  int
}

// NewGenerator 创建短码生成器，minLen 为短码最小长度。
func NewGenerator(minLen int) *Generator {
	if minLen < 1 {
		minLen = 1
	}
	return &Generator{minLen: minLen}
}

// Next 生成下一个短码。
func (g *Generator) Next() string {
	return PadLeft(EncodeBase62(g.counter.Add(1)), g.minLen)
}

// FastForward 将计数器推进到至少 id（用于重启后跳过已持久化的短码段）。
func (g *Generator) FastForward(id int64) {
	for {
		cur := g.counter.Load()
		if id <= cur || g.counter.CompareAndSwap(cur, id) {
			return
		}
	}
}
