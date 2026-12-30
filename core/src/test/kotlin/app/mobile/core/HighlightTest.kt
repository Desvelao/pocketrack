package app.mobile.core

import app.mobile.core.TokenKind.COMMENT
import app.mobile.core.TokenKind.KEY
import app.mobile.core.TokenKind.KEYWORD
import app.mobile.core.TokenKind.NUMBER
import app.mobile.core.TokenKind.STRING
import app.mobile.core.TokenKind.VARIABLE
import org.junit.Assert.assertEquals
import org.junit.Test

class HighlightTest {
    private fun found(text: String, language: Language) = highlight(text, language).map { text.substring(it.start, it.end) to it.kind }

    @Test
    fun `the language comes from the name of the file`() {
        mapOf(
            "compose.yaml" to Language.YAML, "conf/app.YML" to Language.YAML, ".env" to Language.ENV, "db.env" to Language.ENV,
            ".env.local" to Language.ENV, "Dockerfile" to Language.DOCKERFILE, "start.sh" to Language.SHELL,
            "a.json" to Language.JSON, "nginx.conf" to Language.CONF, "README.md" to null, "notes" to null,
        ).forEach { (name, language) -> assertEquals(name, language, Language.of(name)) }
    }

    @Test
    fun `yaml keys, values and comments`() {
        assertEquals(
            listOf("services" to KEY, "web" to KEY, "image" to KEY, "# the site" to COMMENT, "ports" to KEY, "\"80:80\"" to STRING),
            found("services:\n  web:\n    image: nginx:1.27 # the site\n    ports:\n      - \"80:80\"", Language.YAML),
        )
        assertEquals(
            listOf("a" to KEY, "12" to NUMBER, "b" to KEY, "true" to NUMBER, "c" to KEY, "d" to KEY, "1" to NUMBER, "2" to NUMBER),
            found("a: 12\nb: true\nc: version 2 of it's text\nd: [1, 2]", Language.YAML),
        )
    }

    @Test
    fun `yaml variables, block text and quotes over lines`() {
        assertEquals(
            listOf("image" to KEY, "\${TAG:-latest}" to VARIABLE),
            found("image: app:\${TAG:-latest}", Language.YAML),
        )
        assertEquals(
            listOf("run" to KEY, "echo # no comment" to STRING, "next" to KEY),
            found("run: |\n  echo # no comment\nnext: x", Language.YAML),
        )
        assertEquals(
            listOf("a" to KEY, "\"one" to STRING, "  two\"" to STRING, "b" to KEY),
            found("a: \"one\n  two\"\nb: x", Language.YAML),
        )
    }

    @Test
    fun `env settings`() {
        assertEquals(
            listOf(
                "# secrets" to COMMENT, "export" to KEYWORD, "A" to KEY, "'\$x'" to STRING,
                "B" to KEY, "\"y \$Z\"" to STRING, "\$Z" to VARIABLE, "C" to KEY, "8080" to NUMBER,
            ),
            found("# secrets\nexport A='\$x'\nB=\"y \$Z\"\nC=8080", Language.ENV),
        )
    }

    @Test
    fun `shell, dockerfile, json and conf`() {
        assertEquals(
            listOf("PORT" to KEY, "80" to NUMBER, "if" to KEYWORD, "\$PORT" to VARIABLE, "then" to KEYWORD, "fi" to KEYWORD),
            found("PORT=80\nif [ \$PORT ]; then echo a#b; fi", Language.SHELL),
        )
        assertEquals(
            listOf("# build" to COMMENT, "FROM" to KEYWORD, "RUN" to KEYWORD, "\"hi\"" to STRING),
            found("# build\nFROM alpine:3.20\nRUN echo \"hi\"", Language.DOCKERFILE),
        )
        assertEquals(
            listOf("\"a\"" to KEY, "\"# b\"" to STRING, "\"c\"" to KEY, "-1.5" to NUMBER),
            found("{\"a\": \"# b\", \"c\": -1.5}", Language.JSON),
        )
        assertEquals(
            listOf("[web]" to KEYWORD, "port" to KEY, "80" to NUMBER, "; old" to COMMENT, "# end" to COMMENT),
            found("[web]\nport = 80\n; old\nlisten 80; # end", Language.CONF),
        )
    }

    @Test
    fun `plain for unknown files and long texts`() {
        assertEquals(emptyList<Token>(), highlight("a: 1", null))
        assertEquals(emptyList<Token>(), highlight("a: 1\n".repeat(MAX_HIGHLIGHT / 5 + 1), Language.YAML))
    }

    @Test
    fun `half typed text stays in its bounds`() {
        val texts = listOf("", "\n", "\"", "a: \"\\", "\${", "- ", "x: |", "[", "export ", "FROM", "'\n'\n'")
        for (language in Language.entries) for (text in texts) {
            highlight(text, language).forEach { assert(it.start >= 0 && it.end <= text.length && it.start < it.end) { "$language $text $it" } }
        }
    }
}
