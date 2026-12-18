package expressions

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

// n8n's expression extension functions ("data transformation functions"):
// methods such as "x".isEmpty(), [1,2].sum(), $json.obj.keys() and
// (3.14159).round(2). They are added to the built-in prototypes as
// non-enumerable properties, so they never show up in Object.keys or JSON.
// The prelude also defines $if, $ifEmpty, $min, $max and the template
// stringifier used for mixed "=text {{ expr }}" parameters.
const extensionsPrelude = `
(function (G) {
  function def(proto, name, fn) {
    if (Object.prototype.hasOwnProperty.call(proto, name)) return;
    Object.defineProperty(proto, name, { value: fn, writable: true, configurable: true, enumerable: false });
  }
  function isEmptyValue(v) {
    if (v === null || v === undefined) return true;
    if (typeof v === 'string' || Array.isArray(v)) return v.length === 0;
    if (typeof v === 'object') return Object.keys(v).length === 0;
    return false;
  }
  var S = String.prototype, A = Array.prototype, N = Number.prototype, O = Object.prototype, B = Boolean.prototype;

  // Strings
  def(S, 'isEmpty', function () { return this.length === 0; });
  def(S, 'isNotEmpty', function () { return this.length > 0; });
  def(S, 'isBlank', function () { return String(this).trim().length === 0; });
  def(S, 'toInt', function () { return parseInt(String(this).replace(/,/g, ''), 10); });
  def(S, 'toInteger', S.toInt);
  def(S, 'toFloat', function () { return parseFloat(String(this).replace(/,/g, '')); });
  def(S, 'toNumber', function () { var s = String(this).trim(); return s === '' ? NaN : Number(s); });
  def(S, 'toBoolean', function () { var s = String(this).trim().toLowerCase(); return !(s === '' || s === 'false' || s === '0' || s === 'no' || s === 'n' || s === 'off'); });
  def(S, 'isNumeric', function () { var s = String(this).trim(); return s !== '' && !isNaN(Number(s)); });
  def(S, 'isEmail', function () { return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(String(this)); });
  def(S, 'isUrl', function () { return /^https?:\/\/[^\s/$.?#].[^\s]*$/i.test(String(this)); });
  def(S, 'isDomain', function () { return /^[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}$/.test(String(this)); });
  def(S, 'extractDomain', function () {
    var s = String(this).trim();
    var at = s.indexOf('@');
    if (at >= 0 && s.indexOf('/') < 0) return s.slice(at + 1).toLowerCase();
    var m = s.match(/^(?:[a-z][a-z0-9+.-]*:\/\/)?(?:[^@\/]*@)?([^:\/?#]+)/i);
    return m ? m[1].toLowerCase() : undefined;
  });
  def(S, 'extractEmail', function () { var m = String(this).match(/[^\s@<>"']+@[^\s@<>"']+\.[^\s@<>"',;]+/); return m ? m[0] : undefined; });
  def(S, 'extractUrl', function () { var m = String(this).match(/https?:\/\/[^\s"'<>]+/i); return m ? m[0] : undefined; });
  def(S, 'extractUrlPath', function () { var m = String(this).match(/^[a-z][a-z0-9+.-]*:\/\/[^\/?#]*([^?#]*)/i); return m ? (m[1] || '/') : undefined; });
  def(S, 'removeTags', function () { return String(this).replace(/<[^>]*>/g, ''); });
  def(S, 'removeMarkdown', function () {
    return String(this).replace(/!\[[^\]]*\]\([^)]*\)/g, '').replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
      .replace(/[*_~#>]+/g, '').replace(/^\s*[-+]\s+/gm, '').trim();
  });
  def(S, 'replaceSpecialChars', function () { return String(this).normalize('NFD').replace(/[\u0300-\u036f]/g, ''); });
  def(S, 'quote', function (mark) { mark = mark || '"'; return mark + String(this).split(mark).join('\\' + mark) + mark; });
  def(S, 'toTitleCase', function () { return String(this).replace(/\w\S*/g, function (w) { return w.charAt(0).toUpperCase() + w.slice(1).toLowerCase(); }); });
  def(S, 'toSentenceCase', function () { var s = String(this).toLowerCase(); return s.charAt(0).toUpperCase() + s.slice(1); });
  def(S, 'toSnakeCase', function () { return String(this).replace(/([a-z0-9])([A-Z])/g, '$1_$2').replace(/[\s-]+/g, '_').toLowerCase(); });
  def(S, 'toCamelCase', function () { return String(this).toLowerCase().replace(/[^a-zA-Z0-9]+(.)/g, function (m, c) { return c.toUpperCase(); }); });
  def(S, 'toKebabCase', function () { return String(this).replace(/([a-z0-9])([A-Z])/g, '$1-$2').replace(/[\s_]+/g, '-').toLowerCase(); });
  def(S, 'parseJson', function () { return JSON.parse(String(this)); });
  def(S, 'base64Encode', function () { return __n8nBase64Encode(String(this)); });
  def(S, 'base64Decode', function () { return __n8nBase64Decode(String(this)); });
  def(S, 'urlEncode', function (all) { return all ? encodeURIComponent(String(this)) : encodeURI(String(this)); });
  def(S, 'urlDecode', function (all) { return all ? decodeURIComponent(String(this)) : decodeURI(String(this)); });
  def(S, 'hash', function (algo) { return __n8nHash(String(this), algo || 'md5'); });
  def(S, 'toDateTime', function () { return DateTime.fromISO(String(this)); });
  def(S, 'toDate', S.toDateTime);

  // Arrays
  def(A, 'first', function () { return this[0]; });
  def(A, 'last', function () { return this[this.length - 1]; });
  def(A, 'isEmpty', function () { return this.length === 0; });
  def(A, 'isNotEmpty', function () { return this.length > 0; });
  def(A, 'sum', function () { return this.reduce(function (a, b) { return a + Number(b); }, 0); });
  def(A, 'max', function () { return Math.max.apply(null, this.map(Number)); });
  def(A, 'min', function () { return Math.min.apply(null, this.map(Number)); });
  def(A, 'average', function () { return this.length ? this.sum() / this.length : NaN; });
  def(A, 'compact', function () { return this.filter(function (v) { return !isEmptyValue(v); }); });
  def(A, 'chunk', function (size) { var out = []; for (var i = 0; i < this.length; i += size) out.push(this.slice(i, i + size)); return out; });
  def(A, 'randomItem', function () { return this[Math.floor(Math.random() * this.length)]; });
  def(A, 'pluck', function () {
    var fields = Array.prototype.slice.call(arguments);
    return this.map(function (o) {
      if (o === null || typeof o !== 'object') return undefined;
      if (fields.length === 1) return o[fields[0]];
      var r = {}; fields.forEach(function (f) { r[f] = o[f]; }); return r;
    });
  });
  def(A, 'unique', function () {
    var fields = Array.prototype.slice.call(arguments), seen = {}, out = [];
    this.forEach(function (v) {
      var key = fields.length && v && typeof v === 'object'
        ? JSON.stringify(fields.map(function (f) { return v[f]; })) : JSON.stringify(v);
      if (!seen[key]) { seen[key] = true; out.push(v); }
    });
    return out;
  });
  def(A, 'removeDuplicates', A.unique);
  def(A, 'difference', function (other) { var o = other.map(function (x) { return JSON.stringify(x); }); return this.filter(function (x) { return o.indexOf(JSON.stringify(x)) < 0; }); });
  def(A, 'intersection', function (other) { var o = other.map(function (x) { return JSON.stringify(x); }); return this.filter(function (x) { return o.indexOf(JSON.stringify(x)) >= 0; }).unique(); });
  def(A, 'union', function (other) { return this.concat(other).unique(); });
  def(A, 'merge', function (other) {
    var out = {};
    var add = function (o) { if (o && typeof o === 'object') Object.keys(o).forEach(function (k) { if (!(k in out)) out[k] = o[k]; }); };
    this.forEach(add); (other || []).forEach(add);
    return out;
  });
  def(A, 'smartJoin', function (keyField, valueField) { var out = {}; this.forEach(function (o) { if (o) out[o[keyField]] = o[valueField]; }); return out; });
  def(A, 'renameKeys', function () {
    var pairs = Array.prototype.slice.call(arguments);
    return this.map(function (o) {
      if (!o || typeof o !== 'object') return o;
      var r = {}; Object.keys(o).forEach(function (k) { r[k] = o[k]; });
      for (var i = 0; i + 1 < pairs.length; i += 2) { if (pairs[i] in r) { r[pairs[i + 1]] = r[pairs[i]]; delete r[pairs[i]]; } }
      return r;
    });
  });
  def(A, 'toJsonString', function () { return JSON.stringify(this); });

  // Numbers
  def(N, 'round', function (d) { var f = Math.pow(10, d || 0); return Math.round(Number(this) * f) / f; });
  def(N, 'floor', function () { return Math.floor(Number(this)); });
  def(N, 'ceil', function () { return Math.ceil(Number(this)); });
  def(N, 'abs', function () { return Math.abs(Number(this)); });
  def(N, 'isEven', function () { return Number(this) % 2 === 0; });
  def(N, 'isOdd', function () { return Math.abs(Number(this) % 2) === 1; });
  def(N, 'isInteger', function () { return Number.isInteger(Number(this)); });
  def(N, 'toInt', function () { return Math.trunc(Number(this)); });
  def(N, 'toFloat', function () { return Number(this); });
  def(N, 'toBoolean', function () { return Number(this) !== 0; });
  def(N, 'format', function (locale, opts) { try { return Number(this).toLocaleString(locale, opts); } catch (e) { return String(Number(this)); } });
  def(N, 'toDateTime', function (fmt) { var n = Number(this); return fmt === 's' ? DateTime.fromSeconds(n) : DateTime.fromMillis(n); });

  // Booleans
  def(B, 'toInt', function () { return this.valueOf() ? 1 : 0; });
  def(B, 'toNumber', B.toInt);

  // Objects
  def(O, 'isEmpty', function () { return Object.keys(this).length === 0; });
  def(O, 'isNotEmpty', function () { return Object.keys(this).length > 0; });
  def(O, 'hasField', function (k) { return Object.prototype.hasOwnProperty.call(this, k); });
  def(O, 'removeField', function (k) { var r = {}, self = this; Object.keys(self).forEach(function (x) { if (x !== k) r[x] = self[x]; }); return r; });
  def(O, 'removeFieldsContaining', function (v) { var r = {}, self = this; Object.keys(self).forEach(function (x) { if (!(typeof self[x] === 'string' && self[x].indexOf(String(v)) >= 0)) r[x] = self[x]; }); return r; });
  def(O, 'keepFieldsContaining', function (v) { var r = {}, self = this; Object.keys(self).forEach(function (x) { if (typeof self[x] === 'string' && self[x].indexOf(String(v)) >= 0) r[x] = self[x]; }); return r; });
  def(O, 'compact', function () { var r = {}, self = this; Object.keys(self).forEach(function (x) { if (!isEmptyValue(self[x])) r[x] = self[x]; }); return r; });
  def(O, 'merge', function (other) { var r = {}, self = this; Object.keys(self).forEach(function (x) { r[x] = self[x]; }); if (other) Object.keys(other).forEach(function (x) { if (!(x in r)) r[x] = other[x]; }); return r; });
  def(O, 'keys', function () { return Object.keys(this); });
  def(O, 'values', function () { var self = this; return Object.keys(self).map(function (k) { return self[k]; }); });
  def(O, 'toJsonString', function () { return JSON.stringify(this); });
  def(O, 'urlEncode', function () { var self = this; return Object.keys(self).map(function (k) { return encodeURIComponent(k) + '=' + encodeURIComponent(self[k]); }).join('&'); });

  // Globals
  G.$if = function (c, a, b) { return c ? a : b; };
  G.$ifEmpty = function (v, d) { return isEmptyValue(v) ? d : v; };
  G.$min = function () { return Math.min.apply(null, Array.prototype.slice.call(arguments).map(Number)); };
  G.$max = function () { return Math.max.apply(null, Array.prototype.slice.call(arguments).map(Number)); };
  G.__n8nToString = function (v) {
    if (v === null || v === undefined) return '';
    if (typeof v === 'object') {
      if (v.__n8nDateTime) return v.toISO();
      if (v instanceof Date) return v.toISOString();
      try { return JSON.stringify(v); } catch (e) { return String(v); }
    }
    return String(v);
  };
})(this);
`

var (
	preludeOnce    sync.Once
	preludeProgram *goja.Program
	preludeErr     error
)

// installExtensions adds the n8n extension functions to vm.
func installExtensions(vm *goja.Runtime) error {
	preludeOnce.Do(func() {
		preludeProgram, preludeErr = goja.Compile("n8n-extensions", extensionsPrelude, false)
	})
	if preludeErr != nil {
		return preludeErr
	}
	_ = vm.Set("__n8nBase64Encode", func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) })
	_ = vm.Set("__n8nBase64Decode", func(s string) string {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			b, _ = base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
		}
		return string(b)
	})
	_ = vm.Set("__n8nHash", func(s, algo string) string {
		var h hash.Hash
		switch strings.ToLower(algo) {
		case "sha1":
			h = sha1.New()
		case "sha256":
			h = sha256.New()
		case "sha512":
			h = sha512.New()
		case "base64":
			return base64.StdEncoding.EncodeToString([]byte(s))
		default:
			h = md5.New()
		}
		h.Write([]byte(s))
		return hex.EncodeToString(h.Sum(nil))
	})
	_, err := vm.RunProgram(preludeProgram)
	return err
}
