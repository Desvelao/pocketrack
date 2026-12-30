package app.mobile.core

/** The kinds of text files that the editors colour. */
enum class Language {
    YAML, ENV, SHELL, DOCKERFILE, JSON, CONF;

    companion object {
        /** By the name of the file, or null for one that stays plain. */
        fun of(path: String): Language? {
            val name = path.substringAfterLast('/').lowercase()
            val ending = name.substringAfterLast('.', "")
            return when {
                name == ".env" || name.startsWith(".env.") || ending == "env" -> ENV
                name == "dockerfile" || name.startsWith("dockerfile.") || name == "containerfile" || ending == "dockerfile" -> DOCKERFILE
                ending == "yml" || ending == "yaml" -> YAML
                ending == "sh" || ending == "bash" -> SHELL
                ending == "json" -> JSON
                ending in setOf("conf", "cfg", "ini", "toml", "properties") -> CONF
                else -> null
            }
        }
    }
}

enum class TokenKind { COMMENT, KEY, STRING, NUMBER, VARIABLE, KEYWORD }

/** The characters from [start] up to, not including, [end]. A later token goes over an earlier one. */
data class Token(val start: Int, val end: Int, val kind: TokenKind)

/** A longer text stays plain: its colours are laid out again at every key, which lags. */
const val MAX_HIGHLIGHT = 16 * 1024

/**
 * What to colour in a text. It reads line by line and is no parser: unusual syntax can get the wrong colour, and the
 * text is never changed.
 */
fun highlight(text: String, language: Language?): List<Token> {
    if (language == null || text.length > MAX_HIGHLIGHT) return emptyList()
    return Scanner(text, language).scan()
}

private val VARIABLE = Regex("""\$(\{[^}\n]*\}|[A-Za-z_][A-Za-z0-9_]*|[0-9@#?*])""")
private val NUMBER = Regex("""[+-]?(\d+(\.\d+)?([eE][+-]?\d+)?|0x[0-9a-fA-F]+)""")
private val WORDS = setOf("true", "false", "null", "yes", "no", "on", "off", "~")
private val YAML_KEY = Regex("""("(\\.|[^"\\])*"|'[^']*'|[^\s#"'\[\]{}&*!|>,][^#]*?)[ \t]*:(?=[ \t]|$)""")
private val YAML_BLOCK = Regex("""[|>][+-]?\d?[+-]?(?=[ \t]*(#|$))""")
private val ENV_KEY = Regex("""(export[ \t]+)?([A-Za-z_][A-Za-z0-9_.]*)[ \t]*=""")
private val SHELL_KEY = Regex("""([A-Za-z_][A-Za-z0-9_]*)\+?=""")
private val SHELL_WORDS = setOf(
    "if", "then", "else", "elif", "fi", "for", "while", "until", "do", "done", "case", "esac", "in", "function",
    "return", "exit", "export", "local", "readonly", "set",
)
private val INSTRUCTION = Regex(
    """(FROM|RUN|CMD|LABEL|MAINTAINER|EXPOSE|ENV|ADD|COPY|ENTRYPOINT|VOLUME|USER|WORKDIR|ARG|ONBUILD|STOPSIGNAL|HEALTHCHECK|SHELL)(?=\s|$)""",
    RegexOption.IGNORE_CASE,
)
private val CONF_KEY = Regex("""([^\s=:\[#;"'{}][^=:#;"'{}]*?)[ \t]*[=:](?=[ \t]|$|[^/])""")

private class Scanner(private val text: String, private val language: Language) {
    private val tokens = mutableListOf<Token>()

    /** The quote of a string that goes on in the next line. */
    private var open: Char? = null

    /** The indent of the line that started a YAML block of text. */
    private var block: Int? = null

    fun scan(): List<Token> {
        var start = 0
        while (start <= text.length) {
            val end = text.indexOf('\n', start).let { if (it < 0) text.length else it }
            line(start, end)
            start = end + 1
        }
        return tokens
    }

    private fun add(start: Int, end: Int, kind: TokenKind) {
        if (end > start) tokens += Token(start, end, kind)
    }

    private fun variables(start: Int, end: Int) {
        if (language == Language.JSON || language == Language.CONF) return
        VARIABLE.findAll(text.substring(start, end)).forEach { add(start + it.range.first, start + it.range.last + 1, TokenKind.VARIABLE) }
    }

    private fun skipBlanks(from: Int, end: Int): Int {
        var at = from
        while (at < end && text[at].isWhitespace()) at++
        return at
    }

    private fun matchAt(regex: Regex, at: Int, end: Int) = regex.matchAt(text.substring(at, end), 0)

    private fun line(start: Int, end: Int) {
        val first = skipBlanks(start, end)
        block?.let { indent ->
            if (first == end || first - start > indent) {
                add(first, end, TokenKind.STRING)
                variables(first, end)
                return
            }
            block = null
        }
        var at = first
        open?.let { quote -> at = string(start, start, end, quote) }
        if (at == first) at = head(start, first, end)
        body(start, at, end)
    }

    /** What can only be at the start of a line: a key, an instruction, a section. Returns where the rest begins. */
    private fun head(start: Int, first: Int, end: Int): Int {
        var at = first
        when (language) {
            Language.YAML -> {
                while (at < end && text[at] == '-' && (at + 1 == end || text[at + 1] == ' ')) at = skipBlanks(at + 1, end)
                matchAt(YAML_KEY, at, end)?.let {
                    add(at, at + it.groupValues[1].length, TokenKind.KEY)
                    return at + it.value.length
                }
            }
            Language.ENV -> matchAt(ENV_KEY, at, end)?.let {
                val name = it.groups[2]!!.range
                if (it.groups[1] != null) add(at, at + 6, TokenKind.KEYWORD)
                add(at + name.first, at + name.last + 1, TokenKind.KEY)
                return at + it.value.length
            }
            Language.DOCKERFILE -> matchAt(INSTRUCTION, at, end)?.let {
                add(at, at + it.value.length, TokenKind.KEYWORD)
                return at + it.value.length
            }
            Language.CONF -> {
                if (at < end && text[at] == '[') {
                    add(at, end, TokenKind.KEYWORD)
                    return end
                }
                matchAt(CONF_KEY, at, end)?.let {
                    add(at, at + it.groupValues[1].length, TokenKind.KEY)
                    return at + it.value.length
                }
            }
            Language.SHELL, Language.JSON -> Unit
        }
        return at
    }

    /** Strings, comments and words from [from] to the end of the line. */
    private fun body(start: Int, from: Int, end: Int) {
        var at = from
        while (at < end) {
            val c = text[at]
            val before = if (at == start) ' ' else text[at - 1]
            at = when {
                isComment(c, before, start, at) -> { add(at, end, TokenKind.COMMENT); end }
                c == '"' && opensString(before) -> string(at, at + 1, end, '"')
                c == '\'' && language != Language.JSON && opensString(before) -> string(at, at + 1, end, '\'')
                language == Language.YAML && (c == '|' || c == '>') && before == ' ' && matchAt(YAML_BLOCK, at, end) != null -> {
                    block = skipBlanks(start, end) - start
                    at + 1
                }
                c.isWhitespace() || c in SEPARATORS -> at + 1
                else -> word(at, end)
            }
        }
    }

    private fun isComment(c: Char, before: Char, start: Int, at: Int) = when (language) {
        Language.JSON -> false
        Language.DOCKERFILE -> c == '#' && at == skipBlanks(start, at)
        Language.CONF -> (c == '#' || c == ';' && at == skipBlanks(start, at)) && before.isWhitespace()
        Language.SHELL -> c == '#' && (before.isWhitespace() || before == ';')
        Language.YAML, Language.ENV -> c == '#' && before.isWhitespace()
    }

    /** An apostrophe inside a word of plain YAML or of a setting is not a quote. */
    private fun opensString(before: Char) = language == Language.SHELL || before.isWhitespace() || before in SEPARATORS

    /** A string from [from], whose text goes on at [inside]. Returns where it ends, or the end of the line. */
    private fun string(from: Int, inside: Int, end: Int, quote: Char): Int {
        var at = inside
        var closed = false
        while (at < end && !closed) {
            when {
                text[at] == '\\' && quote == '"' -> at += 2
                text[at] == quote -> { at++; closed = true }
                else -> at++
            }
        }
        at = minOf(at, end)
        // Only these go on over lines; elsewhere a lonely quote would colour the rest of the file.
        open = quote.takeIf { !closed && language in setOf(Language.YAML, Language.ENV, Language.SHELL) }
        val isKey = language == Language.JSON && skipBlanks(at, end).let { it < end && text[it] == ':' }
        add(from, at, if (isKey) TokenKind.KEY else TokenKind.STRING)
        if (quote == '"' || language == Language.YAML) variables(from, at)
        return at
    }

    private fun word(from: Int, end: Int): Int {
        // NAME=value, before "=" ends the word.
        if (language == Language.SHELL) matchAt(SHELL_KEY, from, end)?.let {
            add(from, from + it.groupValues[1].length, TokenKind.KEY)
            return from + it.value.length
        }
        var at = from
        // ${NAME:-a value} is one word.
        var depth = 0
        while (at < end) {
            val c = text[at]
            if (c == '{' && at > from && (text[at - 1] == '$' || depth > 0)) depth++
            else if (c == '}' && depth > 0) depth--
            else if (depth == 0 && (c.isWhitespace() || c in SEPARATORS || language == Language.SHELL && (c == '"' || c == '\''))) break
            at++
        }
        val word = text.substring(from, at)
        when {
            language == Language.SHELL && word in SHELL_WORDS -> add(from, at, TokenKind.KEYWORD)
            NUMBER.matches(word) || word.lowercase() in WORDS -> if (isWholeValue(from, at, end)) add(from, at, TokenKind.NUMBER)
            else -> variables(from, at)
        }
        return at
    }

    /** In YAML and settings "version 2 of it" is text, not a number. */
    private fun isWholeValue(from: Int, to: Int, end: Int): Boolean {
        val tag = from > 0 && text[from - 1] == ':' && language != Language.JSON
        // The tag of "nginx:1.27" is not a value.
        if (tag && language != Language.CONF) return false
        if (language == Language.SHELL || language == Language.DOCKERFILE) return true
        var before = from - 1
        while (before >= 0 && (text[before] == ' ' || text[before] == '\t')) before--
        val after = skipBlanks(to, end)
        return (before < 0 || text[before] in "\n:=-[{,") && (after == end || text[after] in ",]}#;")
    }

    private companion object {
        const val SEPARATORS = "[]{}(),;:=|&<>"
    }
}
