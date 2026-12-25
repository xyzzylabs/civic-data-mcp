package portaljoin

import (
	"bytes"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/format"
)

type parquetScalar struct {
	kind    parquet.Kind
	logical *format.LogicalType
}

func parquetType(t parquet.Type) (parquetScalar, error) {
	k := t.Kind()
	logical := t.LogicalType()
	c := parquetScalar{k, logical}
	ok := false
	switch {
	case logical == nil:
		ok = k == parquet.Boolean || k == parquet.Int32 || k == parquet.Int64 || k == parquet.Float || k == parquet.Double
	case logical.Integer != nil:
		w := logical.Integer.BitWidth
		ok = (w == 8 || w == 16 || w == 32) && k == parquet.Int32 || w == 64 && k == parquet.Int64
	case logical.UTF8 != nil:
		ok = k == parquet.ByteArray
	case logical.Date != nil:
		ok = k == parquet.Int32
	case logical.Timestamp != nil:
		ok = k == parquet.Int64 && logical.Timestamp.Unit.String() != ""
	case logical.Decimal != nil:
		d := logical.Decimal
		ok = d.Precision > 0 && d.Precision <= 38 && d.Scale >= 0 && d.Scale <= 18 && d.Scale <= d.Precision &&
			(k == parquet.Int32 && d.Precision <= 9 || k == parquet.Int64 && d.Precision <= 18 || k == parquet.FixedLenByteArray && t.Length() <= 16)
	}
	if !ok {
		return c, fail("unsupported_format", "use flat Parquet scalar text, numeric, boolean, date or timestamp fields")
	}
	return c, nil
}

func (c parquetScalar) text(v parquet.Value) (string, error) {
	if v.IsNull() {
		return parquetNull, nil
	}
	if v.Kind() != c.kind {
		return "", fail("schema_changed", "Parquet value type mismatch")
	}
	if l := c.logical; l != nil {
		switch {
		case l.Timestamp != nil:
			ts := l.Timestamp
			var t time.Time
			switch {
			case ts.Unit.Millis != nil:
				t = time.UnixMilli(v.Int64())
			case ts.Unit.Micros != nil:
				t = time.UnixMicro(v.Int64())
			case ts.Unit.Nanos != nil:
				t = time.Unix(0, v.Int64())
			}
			t = t.UTC()
			if t.Year() < 1 || t.Year() > 9999 {
				return "", fail("schema_changed", "Parquet timestamp out of range")
			}
			if !ts.IsAdjustedToUTC {
				return t.Format("2006-01-02T15:04:05.999999999"), nil
			}
			return t.Format(time.RFC3339Nano), nil
		case l.Date != nil:
			day := time.Unix(int64(v.Int32())*86400, 0).UTC()
			if day.Year() < 1 || day.Year() > 9999 {
				return "", fail("schema_changed", "Parquet date out of range")
			}
			return day.Format(time.DateOnly), nil
		case l.Integer != nil && !l.Integer.IsSigned:
			if c.kind == parquet.Int64 {
				return strconv.FormatUint(v.Uint64(), 10), nil
			}
			return strconv.FormatUint(uint64(v.Uint32()), 10), nil
		case l.Decimal != nil:
			return parquetDecimal(v, l.Decimal)
		}
	}
	switch c.kind {
	case parquet.Int32:
		return strconv.FormatInt(int64(v.Int32()), 10), nil
	case parquet.Int64:
		return strconv.FormatInt(v.Int64(), 10), nil
	case parquet.Boolean:
		return strconv.FormatBool(v.Boolean()), nil
	case parquet.ByteArray:
		b := v.ByteArray()
		if len(b) > maxCSVRecord {
			return "", fail("budget_exceeded", "Parquet text exceeds 8 MiB")
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return "", fail("schema_changed", "expected UTF-8 Parquet text without NUL")
		}
		return string(b), nil
	case parquet.Float, parquet.Double:
		var n float64
		bits := 64
		if c.kind == parquet.Float {
			n = float64(v.Float())
			bits = 32
		} else {
			n = v.Double()
		}
		if math.IsInf(n, 0) || math.IsNaN(n) {
			return "", fail("schema_changed", "non-finite Parquet measurement")
		}
		return strconv.FormatFloat(n, 'f', -1, bits), nil
	}
	return "", fail("schema_changed", "unsupported Parquet value")
}

// Decimal unscaled integers use big-endian two's complement for fixed
// byte arrays. Preserve the declared scale without passing through float.
func parquetDecimal(v parquet.Value, d *format.DecimalType) (string, error) {
	var n big.Int
	switch v.Kind() {
	case parquet.Int32:
		n.SetInt64(int64(v.Int32()))
	case parquet.Int64:
		n.SetInt64(v.Int64())
	case parquet.FixedLenByteArray:
		b := v.ByteArray()
		if len(b) == 0 || len(b) > 16 {
			return "", fail("schema_changed", "invalid fixed-width decimal")
		}
		n.SetBytes(b)
		if b[0]&128 != 0 {
			n.Sub(&n, new(big.Int).Lsh(big.NewInt(1), uint(8*len(b))))
		}
	}
	digits := strings.TrimPrefix(n.String(), "-")
	if len(digits) > int(d.Precision) {
		return "", fail("schema_changed", "Parquet decimal exceeds declared precision")
	}
	scale := int(d.Scale)
	if scale > 0 {
		if len(digits) <= scale {
			digits = strings.Repeat("0", scale+1-len(digits)) + digits
		}
		pos := len(digits) - scale
		digits = digits[:pos] + "." + digits[pos:]
	}
	if n.Sign() < 0 {
		digits = "-" + digits
	}
	return digits, nil
}
