# Expressions

An expression is a small formula in a `Model` or `Trait` document, written between `${` and `}`.
The build computes it and puts the result in its place. The formula language is
[CEL](https://cel.dev), the language Kubernetes uses for its validation rules. It can compare,
calculate, and pick from lists and maps. It cannot loop forever, read a clock, make a random number,
call the cluster or look up an environment variable.

This page describes what works now. The page "Kurel Design" describes what is planned.

## Where an expression stands

- A string that is exactly one `${ ... }` keeps the type of the result: `replicas: "${ inputs.replicas }"`
  becomes `replicas: 3`.
- A string with text around it is a string: `"${ self.name }-web"`.
- `$${` writes a literal `${`.
- `locals[].expr`, `when` and `forEach.in` take exactly one expression and no other text.

## What an expression reads

| Name | Holds |
|---|---|
| `inputs.<name>` | An input, typed by its schema: the value written. One not written, or written as `null`, takes its default; an optional input without a default is `null`, unless it is a group of settings |
| `inputs.<name>.enabled` | The switch of a feature, a boolean |
| `locals.<name>` | A local declared earlier |
| `self.name`, `self.application` | The name of the component (for a trait, of the component that carries it) and of its application |
| `self.selector` | The two labels that select the pods of that component |
| `self.namespace` | The application's namespace in the build, the same for every component at every depth. Flux objects that the build places in a Flux namespace are there instead |
| `components.<id>.name`, `components.<id>.<key>.name` | The name of an object an earlier component generates. Not readable from a local |
| the loop variable | The element, in the name, properties, annotations and traits of a component with `forEach`; not in a `when` |

Test an optional input without a default with `inputs.x == null`. CEL's `has()` is refused.

An input that is an object with declared properties is a group of settings. It is there when nobody
wrote it, so read its keys without a test of the object. In an object that is there, every declared
key is there too, at every depth: it holds the value written, its default or `null`. To give such a
key a value of your own, test the key, as in
`inputs.database.size == null ? '10Gi' : inputs.database.size`. A group that declares
`enabledByDefault` is a feature, switched by its boolean field `enabled`, so a `when` may be that read
alone: `${ inputs.database.enabled }`.

A required key of a feature is required only while the feature is on, so read it, or the whole group
that holds it, only where the switch is known to be true: below a `when` that holds
`inputs.database.enabled`, in the true branch of `inputs.database.enabled ? a : b`, right of
`!inputs.database.enabled ||` or right of `inputs.database.enabled &&`. A group is never absent, so
`inputs.database == null` and `'size' in inputs.database` are refused.

An object below an input that nobody wrote, with no default of its own, is `null` as a whole. A
boolean inside an object has no checked type, apart from a feature's `enabled`, so a `when` compares
it with `== true`.

## Functions

CEL's standard library, cel-go's optional values and seven of its extension libraries (strings,
lists, bindings, encoders, math, regex and network), each at a pinned version, and launcher's own
`sha256`, quantities, `json.encode` and `yaml.encode`. Every expression in the tables below gives the
value beside it.

### Numbers, text and types

| Expression | Gives |
|---|---|
| `int('42') + 1` | `43` |
| `uint(7)` | `uint(7)` |
| `double(3) / 2.0` | `1.5` |
| `string(3) + 'x'` | `'3x'` |
| `bool('true')` | `true` |
| `bytes('ab')` | `b'ab'` |
| `type(1) == int` | `true` |
| `size('abc')` | `3` |
| `'web-1'.contains('b-')` | `true` |
| `'web-1'.startsWith('web')` | `true` |
| `'web-1'.endsWith('-1')` | `true` |
| `'web-1'.matches('^web-[0-9]+$')` | `true` |
| `'web'.charAt(1)` | `'e'` |
| `'a.b.c'.indexOf('.')` | `1` |
| `'a.b.c'.lastIndexOf('.')` | `3` |
| `'Web'.lowerAscii()` | `'web'` |
| `'Web'.upperAscii()` | `'WEB'` |
| `'a-b'.replace('-', '_')` | `'a_b'` |
| `'a,b'.split(',')` | `['a', 'b']` |
| `'registry/app'.substring(9)` | `'app'` |
| `'  x '.trim()` | `'x'` |
| `'%s-%d'.format(['web', 3])` | `'web-3'` |
| `strings.quote('a"b')` | `'"a\\"b"'` |

`format` prints a map whose keys are strings, ints, uints or bools, no two of which print alike, as
`1` and `'1'` do. A key of another type is refused: for a double, a timestamp or a duration, write `string(key)`.
A key that a document writes is a string, also where it is written as a number: `{1: one}` is read
by `['1']`.

### Lists and maps

| Expression | Gives |
|---|---|
| `[1, 2, 3][0]` | `1` |
| `size({'a': 1, 'b': 2})` | `2` |
| `'b' in ['a', 'b']` | `true` |
| `[1, 2] + [3]` | `[1, 2, 3]` |
| `['a', 'b'].join(',')` | `'a,b'` |
| `lists.range(3)` | `[0, 1, 2]` |
| `[1, 2, 3, 4].slice(1, 3)` | `[2, 3]` |
| `[[1], [2, 3]].flatten()` | `[1, 2, 3]` |
| `[1, 2, 2].distinct()` | `[1, 2]` |
| `[3, 1, 2].sort()` | `[1, 2, 3]` |
| `[1, 2, 3].reverse()` | `[3, 2, 1]` |
| `['bb', 'a'].sortBy(s, s.size())` | `['a', 'bb']` |
| `[1, 2, 3].map(x, x * 2)` | `[2, 4, 6]` |
| `[1, 2, 3].filter(x, x > 1)` | `[2, 3]` |
| `[1, 2, 3].all(x, x > 0)` | `true` |
| `[1, 2, 3].exists(x, x == 2)` | `true` |
| `[1, 2, 3].exists_one(x, x > 2)` | `true` |
| `cel.bind(x, inputs.replicas * 2, x + x)` | `12` |

A comprehension (`map`, `filter`, `all`, `exists`) goes over a list, not over a map.

### Math

| Expression | Gives |
|---|---|
| `math.greatest(1, 2)` | `2` |
| `math.least([3, 1, 2])` | `1` |
| `math.abs(-3)` | `3` |
| `math.sign(-3)` | `-1` |
| `math.sqrt(4.0)` | `2.0` |
| `math.ceil(1.5)` | `2.0` |
| `math.floor(1.5)` | `1.0` |
| `math.round(1.5)` | `2.0` |
| `math.trunc(1.5)` | `1.0` |
| `math.isNaN(0.0 / 0.0)` | `true` |
| `math.isInf(1.0 / 0.0)` | `true` |
| `math.isFinite(1.0)` | `true` |
| `math.bitAnd(6, 3)` | `2` |
| `math.bitOr(6, 3)` | `7` |
| `math.bitXor(6, 3)` | `5` |
| `math.bitNot(0)` | `-1` |
| `math.bitShiftLeft(1, 3)` | `8` |
| `math.bitShiftRight(8, 3)` | `1` |

A result that is `NaN` or infinite cannot go into a document.

### Encoding, hashing and patterns

| Expression | Gives |
|---|---|
| `base64.encode(bytes('ab'))` | `'YWI='` |
| `base64.decode('YWI=')` | `b'ab'` |
| `base64.encodeUrl(b'\xfb\xff')` | `'-_8='` |
| `base64.decodeUrl('-_8=')` | `b'\xfb\xff'` |
| `sha256('abc')` | `'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'` |
| `json.encode({'b': 1, 'a': 2})` | `'{"a":2,"b":1}'` |
| `yaml.encode({'b': 1, 'a': 2})` | `'a: 2\nb: 1\n'` |
| `json.parse('{"a": 1}').value().a` | `1` |
| `yaml.parse('a: 1').value().a` | `1` |
| `json.parse('not json').orValue('none')` | `'none'` |
| `regex.extract('item-A', 'item-([A-Z]+)').orValue('')` | `'A'` |
| `regex.extractAll('a1 b2', '[0-9]')` | `['1', '2']` |
| `regex.replace('banana', 'a', 'o')` | `'bonono'` |

`sha256` takes a string or bytes and gives 64 hex characters. `json.encode` and `yaml.encode` write
map keys in byte order, so the same value gives the same text in every build.

### Quantities

Kubernetes quantities, with the functions of the Kubernetes CEL library, ported, and `string` added.

| Expression | Gives |
|---|---|
| `string(quantity('80Gi').add(quantity('80Gi')))` | `'160Gi'` |
| `string(quantity('1Gi').sub(quantity('512Mi')))` | `'512Mi'` |
| `string(quantity('1k').add(24))` | `'1024'` |
| `string(quantity('1000m'))` | `'1'` |
| `quantity('20Gi').isGreaterThan(quantity('10Gi'))` | `true` |
| `quantity('1Gi').isLessThan(quantity('1G'))` | `false` |
| `quantity('200m').compareTo(quantity('0.2'))` | `0` |
| `quantity('1Gi') == quantity('1024Mi')` | `true` |
| `sign(quantity('-2'))` | `-1` |
| `quantity('1Ki').isInteger()` | `true` |
| `quantity('1Ki').asInteger()` | `1024` |
| `quantity('1500m').asApproximateFloat()` | `1.5` |
| `isQuantity('1GiB')` | `false` |

- A document holds no quantity, so a hole and a local end with `string(value)`.
- A quantity outside the signed 64-bit range is refused, also as the result of `add` or `sub`, and so
  is a text of more than 100 characters.
- A result of `add` or `sub` must be one that `quantity` reads back: `-4Ei` plus `-4Ei` is refused,
  because its text, `-8Ei`, is.
- `isInteger` and `asInteger` follow the Kubernetes library, where the answer depends on how the
  quantity is held: both say no for `1000m`, `1.0` and a number written with 19 digits, leading
  zeros not counted.

### IP addresses and CIDRs

The address functions of the Kubernetes CEL library, from cel-go's network library, which adds
`isMask`.

| Expression | Gives |
|---|---|
| `isIP('10.0.0.256')` | `false` |
| `string(ip('2001:DB8::0:1'))` | `'2001:db8::1'` |
| `ip.isCanonical('2001:DB8::1')` | `false` |
| `ip('10.0.0.1').family()` | `4` |
| `ip('2001:db8::1') == ip('2001:DB8:0::1')` | `true` |
| `ip('0.0.0.0').isUnspecified()` | `true` |
| `ip('127.0.0.1').isLoopback()` | `true` |
| `ip('ff02::1').isLinkLocalMulticast()` | `true` |
| `ip('169.254.169.254').isLinkLocalUnicast()` | `true` |
| `ip('10.0.0.1').isGlobalUnicast()` | `true` |
| `isCIDR('10.0.0.0/33')` | `false` |
| `cidr('10.0.0.0/8').containsIP('10.1.2.3')` | `true` |
| `cidr('10.0.0.0/8').containsCIDR('10.1.0.0/16')` | `true` |
| `string(cidr('192.168.1.5/24').ip())` | `'192.168.1.5'` |
| `string(cidr('192.168.1.5/24').masked())` | `'192.168.1.0/24'` |
| `cidr('10.0.0.0/8').prefixLength()` | `8` |
| `cidr('192.168.1.5/24').isMask()` | `false` |
| `cidr('192.168.1.5/24') == cidr('192.168.1.0/24')` | `false` |

- A document holds no address and no CIDR, so a hole and a local end with `string(value)`.
  `format` prints neither.
- An address and a CIDR have no type name to compare with: `net.IP` and `net.CIDR` name no type
  here.
- An IPv4-mapped IPv6 address such as `::ffff:1.2.3.4`, an address with a zone and an IPv4 number
  with a leading zero are refused. An IPv6 address with a dotted ending, such as
  `64:ff9b::192.0.2.1`, is read.
- A CIDR may have bits set beyond its prefix, as `192.168.1.5/24` has. `isMask` says that it has
  none, and `masked` clears them.
- A text written in `ip(...)` or `cidr(...)` that does not parse is refused when the document loads,
  and the refusal quotes it. Every other text that does not parse, computed or given to another
  function, fails when the expression runs, and the failure quotes no value. `isIP` and `isCIDR`
  give `false` for it.

### Times and durations

| Expression | Gives |
|---|---|
| `timestamp('2026-03-04T05:06:07.008Z').getFullYear()` | `2026` |
| `timestamp('2026-03-04T05:06:07.008Z').getMonth()` | `2` |
| `timestamp('2026-03-04T05:06:07.008Z').getDate()` | `4` |
| `timestamp('2026-03-04T05:06:07.008Z').getDayOfMonth()` | `3` |
| `timestamp('2026-03-04T05:06:07.008Z').getDayOfWeek()` | `3` |
| `timestamp('2026-03-04T05:06:07.008Z').getDayOfYear()` | `62` |
| `timestamp('2026-03-04T05:06:07.008Z').getHours()` | `5` |
| `timestamp('2026-03-04T05:06:07.008Z').getMinutes()` | `6` |
| `timestamp('2026-03-04T05:06:07.008Z').getSeconds()` | `7` |
| `timestamp('2026-03-04T05:06:07.008Z').getMilliseconds()` | `8` |
| `timestamp('2026-03-04T05:06:07.008Z').getHours('+01:00')` | `6` |
| `string(timestamp('2026-03-28T00:00:00+01:00') + duration('48h'))` | `'2026-03-30T00:00:00+01:00'` |
| `string(duration('90m'))` | `'5400s'` |

An expression cannot ask for the current time. A timestamp or a duration goes into a document as
`string(value)`.

A timestamp keeps the offset its text was written with, on every machine. A time function takes
`'UTC'`, the empty text or an offset such as `'+01:00'` as its zone, and no zone name such as `'Europe/Brussels'`,
because the rules of a named zone differ between machines. The property `timeZone` of a `cronjob`
component, or of a schedule of a Flux input provider, is another thing: the cluster reads it, and it
takes zone names.

Every document and values file is read the same way. An unquoted date or time, as in `2026-01-01`,
is its text, as a value and as a map key. A map key that is a number or a boolean is its text as
written, so `0x10` stays `0x10`. Helm reads that key as `16`, in a values file too; kurel does not.
Number and boolean values keep their type. A map key is written as plain or quoted text, not as an
alias and without an anchor or a tag, and two keys that are one text are refused. The same holds for
the text that `yaml.parse` reads. To compute with a time, write `timestamp(x)`.

## Conditionals and `null`

Both branches of `c ? a : b` need one type, and `null` has its own, so `c ? 'a' : null` is refused.
Write an empty value of the other type: `''`, `0`, `[]` or a map with the same keys. To leave a
property out, use an [optional value](#leaving-a-property-out). A read from another component has no
checked type, so `c ? components.db.name : null` passes the type check.

## Optional values

Some functions give an *optional* value, one that may be absent: `json.parse`, `yaml.parse` and
`regex.extract`, and `optional.of(x)` and `optional.none()` make one. A document cannot hold one, so
end it with `.orValue(x)`, except where it decides whether a property is there at all.

| Expression | Gives |
|---|---|
| `optional.of(1).value()` | `1` |
| `optional.of(1).hasValue()` | `true` |
| `optional.none().orValue(2)` | `2` |
| `optional.ofNonZeroValue('').hasValue()` | `false` |
| `optional.none().or(optional.of(3)).value()` | `3` |
| `optional.of(1).optMap(v, v + 1).value()` | `2` |

CEL's optional syntax (`.?key`, `[?key]`) is refused: each would give a default for a misspelled key.

### Leaving a property out

Where one expression is the whole value of a property, it may give an optional value.
`optional.none()` leaves the property out, as an unset input does, and `optional.of(v)` is `v`:

```yaml {check="snippet"}
recovery: "${ inputs.restoreFrom == null ? optional.none() : optional.of({'source': {'serverName': inputs.restoreFrom, 'objectStoreName': 'shop-store'}}) }"
```

- The property is one of a component or of a trait, at any depth, or an item of a list. The value
  has any type that a document holds.
- It does not work in a text with other characters around the expression, in `when`, `forEach.in`,
  a local, `name`, an annotation, an output or a check, nor inside a list or a map that the
  expression builds.
- In a list, `none` does not drop the item. It is a null item, as an unset input is, and the build
  refuses that in a list that a property declares. Under a key that the schema leaves free, the key
  stays with `null`, as with an unset input.
- `c ? null : optional.of(x)` is refused. Write `optional.none()` in place of `null`.

## Coming from Helm

| A Helm author writes | In kurel |
|---|---|
| `default`, `empty`, `coalesce` | A default in the schema; `x == null ? a : x` for an input or a declared key that may stay unset, and `'k' in m ? m.k : a` for a key of a map or of a parsed value that may not be there |
| `ternary`, `if` | `cond ? a : b`; `when` on a component or a trait |
| `upper`, `lower`, `trim`, `replace`, `split`, `join`, `substr`, `contains`, `hasPrefix`, `hasSuffix`, `quote`, `printf` | `upperAscii`, `lowerAscii`, `trim`, `replace`, `split`, `join`, `substring`, `contains`, `startsWith`, `endsWith`, `strings.quote`, `format` |
| `first`, `last`, `rest`, `uniq`, `sortAlpha`, `concat`, `until`, `has` on a list | `x[0]`, `x[size(x) - 1]`, `slice`, `distinct`, `sort`, `+`, `lists.range`, `in` |
| `regexMatch`, `regexFind`, `regexFindAll`, `regexReplaceAll` | `matches`, `regex.extract`, `regex.extractAll`, `regex.replace` |
| `max`, `min`, `floor`, `ceil`, `round`, `abs` | `math.greatest`, `math.least`, `math.floor`, `math.ceil`, `math.round`, `math.abs` |
| `b64enc`, `b64dec` | `base64.encode`, `base64.decode` (`encode` takes bytes: `base64.encode(bytes(s))`) |
| `fromYaml`, `fromJson`, `toYaml`, `toJson` | `yaml.parse`, `json.parse`, `yaml.encode`, `json.encode` |
| `sha256sum` | `sha256` |
| `indent`, `nindent` | Never needed: an expression stands in a value, not in YAML text |
| `now`, `randAlphaNum`, `uuidv4`, `lookup`, `env` | Never: no clock, no random number, no cluster call and no environment variable to look up |
| `tpl`, `include` | Never: a value is data, and a model replaces `include` |

## Limits

An expression has at most 4096 characters. One that does too much work, or builds too large a
value, stops the build with an error that names it. The exact rules, including what each parser
refuses, are in the Component Models reference, section "CEL environment".
