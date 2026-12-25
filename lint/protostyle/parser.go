package protostyle

import (
	"strings"
)

// declKind classifies a protobuf declaration checked by protostyle.
type declKind string

const (
	// declMessage identifies a message declaration.
	declMessage declKind = "message"
	// declEnum identifies an enum declaration.
	declEnum declKind = "enum"
	// declEnumValue identifies an enum value declaration.
	declEnumValue declKind = "enum value"
	// declService identifies a service declaration.
	declService declKind = "service"
	// declRPC identifies a service RPC declaration.
	declRPC declKind = "rpc"
	// declField identifies a message or oneof field declaration.
	declField declKind = "field"
)

// declaration holds one parsed protobuf declaration and its attached doc comment.
type declaration struct {
	// kind names the declaration construct.
	kind declKind
	// name is the identifier written in the .proto file.
	name string
	// expected is the identifier that must open the declaration's doc comment.
	expected string
	// line is the 1-based starting line of the declaration.
	line int
	// col is the 1-based starting column of the declaration.
	col int
	// doc is the cleaned text of the immediately preceding comment block, or empty.
	doc string
}

// tokenKind classifies one lexical unit of a .proto file.
type tokenKind int

const (
	// tokEOF marks the end of input.
	tokEOF tokenKind = iota
	// tokIdent matches an identifier or keyword.
	tokIdent
	// tokNumber matches a numeric literal.
	tokNumber
	// tokString matches a quoted string literal.
	tokString
	// tokSymbol matches a single-character punctuation token.
	tokSymbol
	// tokComment matches a line or block comment.
	tokComment
)

// token represents one scanned unit with its 1-based source span.
type token struct {
	// kind identifies the token category.
	kind tokenKind
	// text is the raw slice text of the token.
	text string
	// line is the 1-based starting line.
	line int
	// col is the 1-based starting column.
	col int
	// endLine is the 1-based ending line.
	endLine int
}

// blockKind tracks the enclosing protobuf block scope.
type blockKind int

const (
	// blockTop is file scope.
	blockTop blockKind = iota
	// blockMessage is inside a message or group body.
	blockMessage
	// blockEnum is inside an enum body.
	blockEnum
	// blockService is inside a service body.
	blockService
	// blockOneof is inside a oneof body.
	blockOneof
	// blockExtend is inside an extend body.
	blockExtend
	// blockOther is inside an option literal or RPC body.
	blockOther
)

// parseDeclarations extracts checkable protobuf declarations and their attached
// doc comments from src. It returns true in generated when the file header
// marks the schema as generated output.
func parseDeclarations(src []byte) (decls []declaration, generated bool) {
	// Tokenize the source once, keeping comments so doc attachment sees blank lines.
	tokens := tokenizeProto(src)
	generated = hasGeneratedHeader(tokens)

	// Walk tokens with an explicit block stack to classify declarations.
	p := protoParser{
		tokens: tokens,
		stack:  []blockKind{blockTop},
	}
	for {
		tok := p.peek()
		if tok.kind == tokEOF {
			break
		}

		// Close the active block when its matching brace arrives.
		if tok.kind == tokSymbol && tok.text == "}" {
			p.advance()
			if len(p.stack) > 1 {
				p.stack = p.stack[:len(p.stack)-1]
			}
			p.clearDoc()
			continue
		}

		// Ignore stray semicolons and reset any pending comment.
		if tok.kind == tokSymbol && tok.text == ";" {
			p.advance()
			p.clearDoc()
			continue
		}

		// Dispatch based on the innermost enclosing block.
		switch p.scope() {
		case blockTop, blockMessage:
			p.parseMessageOrTop()
		case blockOneof:
			p.parseOneofItem()
		case blockEnum:
			p.parseEnumItem()
		case blockService:
			p.parseServiceItem()
		case blockExtend, blockOther:
			p.skipStatementOrBlock()
		}
	}
	return p.decls, generated
}

// protoParser holds the cursor, pending doc comment, and enclosing scopes.
type protoParser struct {
	// tokens is the complete token stream including comments.
	tokens []token
	// pos is the index of the next unread token in tokens.
	pos int
	// stack tracks nested block kinds from file scope to the current scope.
	stack []blockKind
	// decls collects extracted declarations in source order.
	decls []declaration
	// docTokens accumulates contiguous comments preceding the next declaration.
	docTokens []token
	// lastTokenEndLine records the end line of the most recent non-comment token.
	lastTokenEndLine int
}

// scope returns the innermost enclosing block kind.
func (p *protoParser) scope() blockKind {
	return p.stack[len(p.stack)-1]
}

// peek consumes comments into docTokens and returns the next code token.
func (p *protoParser) peek() token {
	for p.pos < len(p.tokens) && p.tokens[p.pos].kind == tokComment {
		c := p.tokens[p.pos]
		p.pos++

		// Ignore trailing inline comments on the same line as prior code.
		if p.lastTokenEndLine > 0 && c.line == p.lastTokenEndLine {
			continue
		}

		// Reset accumulated comments when separated by a blank line.
		if len(p.docTokens) > 0 && c.line > p.docTokens[len(p.docTokens)-1].endLine+1 {
			p.docTokens = p.docTokens[:0]
		}
		p.docTokens = append(p.docTokens, c)
	}
	if p.pos >= len(p.tokens) {
		return token{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

// advance consumes and returns the next code token.
func (p *protoParser) advance() token {
	// Return EOF without advancing past the end of the token slice.
	tok := p.peek()
	if tok.kind == tokEOF {
		return tok
	}
	p.pos++
	p.lastTokenEndLine = tok.endLine
	return tok
}

// takeDoc returns the attached doc comment if it directly precedes targetLine.
func (p *protoParser) takeDoc(targetLine int) string {
	defer p.clearDoc()
	if len(p.docTokens) == 0 {
		return ""
	}
	if targetLine > p.docTokens[len(p.docTokens)-1].endLine+1 {
		return ""
	}
	return joinDocComments(p.docTokens)
}

// clearDoc drops any pending doc comment tokens.
func (p *protoParser) clearDoc() {
	p.docTokens = p.docTokens[:0]
}

// parseMessageOrTop handles declarations at file scope or inside a message.
func (p *protoParser) parseMessageOrTop() {
	// Ignore non-identifier tokens and clear any attached comment.
	tok := p.peek()
	if tok.kind != tokIdent {
		p.advance()
		p.clearDoc()
		return
	}

	// Handle keywords that introduce nested blocks or non-field directives.
	switch tok.text {
	case "message":
		if p.isFieldNamedKeyword() {
			break
		}
		p.parseNamedBlock(declMessage, blockMessage)
		return
	case "enum":
		if p.isFieldNamedKeyword() {
			break
		}
		p.parseNamedBlock(declEnum, blockEnum)
		return
	case "service":
		if p.isFieldNamedKeyword() {
			break
		}
		p.parseNamedBlock(declService, blockService)
		return
	case "oneof":
		if p.isFieldNamedKeyword() {
			break
		}
		p.parseOneofBlock()
		return
	case "extend":
		if p.isFieldNamedKeyword() {
			break
		}
		p.parseExtendBlock()
		return
	case "syntax", "edition", "package", "import", "option", "reserved", "extensions":
		if p.scope() == blockTop || !p.isFieldNamedKeyword() {
			p.clearDoc()
			p.skipStatementOrBlock()
			return
		}
	}

	// Only message scope declares fields.
	if p.scope() == blockMessage {
		p.parseField(true)
		return
	}
	p.clearDoc()
	p.skipStatementOrBlock()
}

// parseOneofItem handles fields and options inside a oneof block.
func (p *protoParser) parseOneofItem() {
	tok := p.peek()
	if tok.kind == tokIdent && tok.text == "option" && !p.isFieldNamedKeyword() {
		p.clearDoc()
		p.skipStatementOrBlock()
		return
	}
	p.parseField(false)
}

// parseEnumItem handles enum values, options, and reserved directives.
func (p *protoParser) parseEnumItem() {
	// Skip non-identifier tokens and enum-level directives.
	tok := p.peek()
	if tok.kind != tokIdent {
		p.advance()
		p.clearDoc()
		return
	}
	if (tok.text == "option" || tok.text == "reserved") && !p.isEnumValue() {
		p.clearDoc()
		p.skipStatementOrBlock()
		return
	}

	// Record the enum value name and skip through its terminating semicolon.
	doc := p.takeDoc(tok.line)
	nameTok := p.advance()
	if p.peek().kind == tokSymbol && p.peek().text == "=" {
		p.decls = append(p.decls, declaration{
			kind:     declEnumValue,
			name:     nameTok.text,
			expected: nameTok.text,
			line:     nameTok.line,
			col:      nameTok.col,
			doc:      doc,
		})
	}
	p.skipStatementOrBlock()
}

// parseServiceItem handles RPC declarations and service options.
func (p *protoParser) parseServiceItem() {
	// Skip non-RPC statements inside a service block.
	tok := p.peek()
	if tok.kind != tokIdent {
		p.advance()
		p.clearDoc()
		return
	}
	if tok.text != "rpc" {
		p.clearDoc()
		p.skipStatementOrBlock()
		return
	}

	// Capture the RPC declaration line and attached comment.
	doc := p.takeDoc(tok.line)
	p.advance()
	nameTok := p.peek()
	if nameTok.kind == tokIdent {
		p.advance()
		p.decls = append(p.decls, declaration{
			kind:     declRPC,
			name:     nameTok.text,
			expected: nameTok.text,
			line:     nameTok.line,
			col:      nameTok.col,
			doc:      doc,
		})
	}
	p.skipStatementOrBlock()
}

// parseNamedBlock records a message, enum, or service declaration and pushes its scope.
func (p *protoParser) parseNamedBlock(kind declKind, next blockKind) {
	// Read the keyword, its attached comment, and the declared identifier.
	kw := p.advance()
	doc := p.takeDoc(kw.line)
	nameTok := p.peek()
	if nameTok.kind != tokIdent {
		p.skipStatementOrBlock()
		return
	}

	// Record the declaration and enter its body scope when '{' follows.
	p.advance()
	p.decls = append(p.decls, declaration{
		kind:     kind,
		name:     nameTok.text,
		expected: nameTok.text,
		line:     nameTok.line,
		col:      nameTok.col,
		doc:      doc,
	})
	if p.peek().kind == tokSymbol && p.peek().text == "{" {
		p.advance()
		p.stack = append(p.stack, next)
		return
	}
	p.skipStatementOrBlock()
}

// parseOneofBlock enters a oneof body without requiring a comment on the group name.
func (p *protoParser) parseOneofBlock() {
	p.advance()
	p.clearDoc()
	for {
		tok := p.peek()
		if tok.kind == tokEOF || (tok.kind == tokSymbol && tok.text == ";") {
			if tok.kind != tokEOF {
				p.advance()
			}
			return
		}
		if tok.kind == tokSymbol && tok.text == "{" {
			p.advance()
			p.stack = append(p.stack, blockOneof)
			return
		}
		p.advance()
	}
}

// parseExtendBlock enters an extend block whose fields are not message struct fields.
func (p *protoParser) parseExtendBlock() {
	p.advance()
	p.clearDoc()
	for {
		tok := p.peek()
		if tok.kind == tokEOF || (tok.kind == tokSymbol && tok.text == ";") {
			if tok.kind != tokEOF {
				p.advance()
			}
			return
		}
		if tok.kind == tokSymbol && tok.text == "{" {
			p.advance()
			p.stack = append(p.stack, blockExtend)
			return
		}
		p.advance()
	}
}

// parseField parses a message or oneof field declaration and records its contract.
func (p *protoParser) parseField(allowLabel bool) {
	// Detach any doc comment directly preceding the field start.
	first := p.peek()
	doc := p.takeDoc(first.line)

	// Consume an optional proto2/proto3 field label when followed by a type.
	if allowLabel && first.kind == tokIdent && (first.text == "repeated" || first.text == "optional" || first.text == "required") {
		p.advance()
	}

	// Skip proto2 group declarations after entering their body.
	typeStart := p.peek()
	if typeStart.kind == tokIdent && typeStart.text == "group" {
		p.advance()
		for {
			tok := p.peek()
			if tok.kind == tokEOF || (tok.kind == tokSymbol && tok.text == ";") {
				if tok.kind != tokEOF {
					p.advance()
				}
				return
			}
			if tok.kind == tokSymbol && tok.text == "{" {
				p.advance()
				p.stack = append(p.stack, blockMessage)
				return
			}
			p.advance()
		}
	}

	// Consume a map<K, V> type or a possibly qualified type name.
	if typeStart.kind == tokIdent && typeStart.text == "map" && p.nextCodeToken(1).text == "<" {
		p.advance()
		p.skipBalanced("<", ">")
	} else {
		p.skipTypeName()
	}

	// Record the field identifier when followed by '='.
	nameTok := p.peek()
	if nameTok.kind == tokIdent {
		p.advance()
		if p.peek().kind == tokSymbol && p.peek().text == "=" {
			p.decls = append(p.decls, declaration{
				kind:     declField,
				name:     nameTok.text,
				expected: goCamelCase(nameTok.text),
				line:     nameTok.line,
				col:      nameTok.col,
				doc:      doc,
			})
		}
	}
	p.skipStatementOrBlock()
}

// skipTypeName consumes a proto type name such as string or .pkg.Outer.Inner.
func (p *protoParser) skipTypeName() {
	if p.peek().kind == tokSymbol && p.peek().text == "." {
		p.advance()
	}
	for {
		tok := p.peek()
		if tok.kind != tokIdent {
			return
		}
		p.advance()
		if p.peek().kind == tokSymbol && p.peek().text == "." {
			p.advance()
			continue
		}
		return
	}
}

// skipBalanced skips a delimited span starting at open and ending at its match.
func (p *protoParser) skipBalanced(open, close string) {
	if p.peek().kind != tokSymbol || p.peek().text != open {
		return
	}
	depth := 0
	for {
		tok := p.peek()
		if tok.kind == tokEOF {
			return
		}
		p.advance()
		if tok.kind == tokSymbol && tok.text == open {
			depth++
		} else if tok.kind == tokSymbol && tok.text == close {
			depth--
			if depth == 0 {
				return
			}
		}
	}
}

// skipStatementOrBlock consumes tokens through the next top-level ';' or '{...}' block.
func (p *protoParser) skipStatementOrBlock() {
	braceDepth := 0
	bracketDepth := 0
	for {
		tok := p.peek()
		if tok.kind == tokEOF {
			return
		}
		if tok.kind == tokSymbol && tok.text == "}" && braceDepth == 0 && bracketDepth == 0 {
			return
		}
		p.advance()
		if tok.kind != tokSymbol {
			continue
		}
		switch tok.text {
		case "{":
			braceDepth++
		case "}":
			if braceDepth > 0 {
				braceDepth--
				if braceDepth == 0 && bracketDepth == 0 && p.peek().text != ";" {
					return
				}
			}
		case "[":
			bracketDepth++
		case "]":
			if bracketDepth > 0 {
				bracketDepth--
			}
		case ";":
			if braceDepth == 0 && bracketDepth == 0 {
				return
			}
		}
	}
}

// isFieldNamedKeyword reports whether the current token starts a field declaration
// rather than a keyword construct, using the next code token.
func (p *protoParser) isFieldNamedKeyword() bool {
	next := p.nextCodeToken(1)
	return next.kind == tokSymbol && next.text == "="
}

// isEnumValue reports whether the current token is followed directly by '='.
func (p *protoParser) isEnumValue() bool {
	next := p.nextCodeToken(1)
	return next.kind == tokSymbol && next.text == "="
}

// nextCodeToken returns the nth non-comment token starting from the current cursor.
func (p *protoParser) nextCodeToken(offset int) token {
	seen := 0
	for i := p.pos; i < len(p.tokens); i++ {
		if p.tokens[i].kind == tokComment {
			continue
		}
		if seen == offset {
			return p.tokens[i]
		}
		seen++
	}
	return token{kind: tokEOF}
}

// hasGeneratedHeader reports whether leading comments mark the file as generated.
func hasGeneratedHeader(tokens []token) bool {
	for _, tok := range tokens {
		if tok.kind != tokComment {
			return false
		}
		if strings.Contains(tok.text, "Code generated") && strings.Contains(tok.text, "DO NOT EDIT") {
			return true
		}
	}
	return false
}

// joinDocComments normalizes line and block comment tokens into plain lines.
func joinDocComments(tokens []token) string {
	var lines []string
	for _, tok := range tokens {
		if strings.HasPrefix(tok.text, "//") {
			body := strings.TrimPrefix(tok.text, "//")
			body = strings.TrimPrefix(body, " ")
			lines = append(lines, strings.TrimRight(body, " \t\r"))
			continue
		}
		body := strings.TrimPrefix(tok.text, "/*")
		body = strings.TrimSuffix(body, "*/")
		for line := range strings.SplitSeq(body, "\n") {
			trimmed := strings.TrimSpace(line)
			trimmed = strings.TrimPrefix(trimmed, "*")
			trimmed = strings.TrimPrefix(trimmed, " ")
			lines = append(lines, strings.TrimRight(trimmed, " \t\r"))
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// tokenizeProto lexes a .proto source buffer into tokens while tracking lines.
func tokenizeProto(src []byte) []token {
	// Initialize token storage and 1-based cursor tracking.
	var tokens []token
	line := 1
	col := 1
	i := 0
	n := len(src)

	// advanceByte consumes one byte and updates line and column counters.
	advanceByte := func() byte {
		b := src[i]
		i++
		if b == '\n' {
			line++
			col = 1
		} else {
			col++
		}
		return b
	}

	// Scan tokens across the full buffer, skipping horizontal and vertical whitespace.
	for i < n {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			advanceByte()
			continue
		}

		// Scan line comments.
		if b == '/' && i+1 < n && src[i+1] == '/' {
			start, sLine, sCol := i, line, col
			for i < n && src[i] != '\n' {
				advanceByte()
			}
			tokens = append(tokens, token{
				kind:    tokComment,
				text:    string(src[start:i]),
				line:    sLine,
				col:     sCol,
				endLine: sLine,
			})
			continue
		}

		// Scan block comments.
		if b == '/' && i+1 < n && src[i+1] == '*' {
			start, sLine, sCol := i, line, col
			advanceByte()
			advanceByte()
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				advanceByte()
			}
			if i+1 < n {
				advanceByte()
				advanceByte()
			}
			tokens = append(tokens, token{
				kind:    tokComment,
				text:    string(src[start:i]),
				line:    sLine,
				col:     sCol,
				endLine: line,
			})
			continue
		}

		// Scan quoted string literals with backslash escapes.
		if b == '"' || b == '\'' {
			quote := b
			start, sLine, sCol := i, line, col
			advanceByte()
			for i < n {
				c := advanceByte()
				if c == '\\' && i < n {
					advanceByte()
					continue
				}
				if c == quote {
					break
				}
			}
			tokens = append(tokens, token{
				kind:    tokString,
				text:    string(src[start:i]),
				line:    sLine,
				col:     sCol,
				endLine: line,
			})
			continue
		}

		// Scan identifiers and keywords.
		if isIdentStart(b) {
			start, sLine, sCol := i, line, col
			for i < n && isIdentPart(src[i]) {
				advanceByte()
			}
			tokens = append(tokens, token{
				kind:    tokIdent,
				text:    string(src[start:i]),
				line:    sLine,
				col:     sCol,
				endLine: sLine,
			})
			continue
		}

		// Scan numeric literals (including optional leading '-' for enum values).
		if isASCIIDigit(b) || (b == '-' && i+1 < n && isASCIIDigit(src[i+1])) {
			start, sLine, sCol := i, line, col
			advanceByte()
			for i < n && (isIdentPart(src[i]) || src[i] == '.') {
				advanceByte()
			}
			tokens = append(tokens, token{
				kind:    tokNumber,
				text:    string(src[start:i]),
				line:    sLine,
				col:     sCol,
				endLine: sLine,
			})
			continue
		}

		// Scan single-character punctuation symbols.
		sLine, sCol := line, col
		advanceByte()
		tokens = append(tokens, token{
			kind:    tokSymbol,
			text:    string(b),
			line:    sLine,
			col:     sCol,
			endLine: sLine,
		})
	}
	return tokens
}

// isIdentStart reports whether b may start a protobuf identifier.
func isIdentStart(b byte) bool {
	return isASCIILower(b) || (b >= 'A' && b <= 'Z') || b == '_'
}

// isIdentPart reports whether b may continue a protobuf identifier.
func isIdentPart(b byte) bool {
	return isIdentStart(b) || isASCIIDigit(b)
}

// isASCIILower reports whether b is an ASCII lowercase letter.
func isASCIILower(b byte) bool {
	return b >= 'a' && b <= 'z'
}

// isASCIIDigit reports whether b is an ASCII decimal digit.
func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// goCamelCase converts a protobuf identifier to the UpperCamelCase Go identifier
// generated by protoc-gen-go and protoc-gen-go-lite (strs.GoCamelCase).
func goCamelCase(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '.' && i+1 < len(s) && isASCIILower(s[i+1]):
			// Skip '.' before a lowercase letter.
		case c == '.':
			b = append(b, '_')
		case c == '_' && (i == 0 || s[i-1] == '.'):
			b = append(b, 'X')
		case c == '_' && i+1 < len(s) && isASCIILower(s[i+1]):
			// Drop '_' before a lowercase letter so the next byte uppercases.
		case isASCIIDigit(c):
			b = append(b, c)
		default:
			if isASCIILower(c) {
				c -= 'a' - 'A'
			}
			b = append(b, c)
			for ; i+1 < len(s) && isASCIILower(s[i+1]); i++ {
				b = append(b, s[i+1])
			}
		}
	}
	return string(b)
}
