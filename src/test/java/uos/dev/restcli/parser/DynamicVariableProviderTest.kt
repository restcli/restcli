package uos.dev.restcli.parser

import com.google.common.truth.Truth.assertThat
import org.junit.jupiter.api.Test
import org.junit.jupiter.params.ParameterizedTest
import org.junit.jupiter.params.provider.CsvSource
import java.time.Instant

class DynamicVariableProviderTest {
    private val provider = DynamicVariableProviderImpl()

    @ParameterizedTest
    @CsvSource(
        value = [
            "\$uuid | ^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}$",
            "\$random.uuid | ^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}$",
            "\$timestamp | ^\\d{10}$",
            "\$randomInt | ^\\d{1,3}$",
            "\$random.integer | ^\\d{1,3}$",
            "\$random.float | ^\\d{1,3}(\\.\\d+)?(E-?\\d+)?$",
            "\$random.email | ^[a-z]{8}@[a-z]{6}\\.com$",
        ],
        delimiter = '|'
    )
    fun `generates IntelliJ dynamic variables`(name: String, pattern: String) {
        assertThat(provider(name)).matches(pattern)
    }

    @Test
    fun `isoTimestamp is a parseable ISO-8601 instant`() {
        val value = provider("\$isoTimestamp")
        assertThat(value).isNotNull()
        Instant.parse(value)
    }

    @Test
    fun `unknown or non-dollar names are not resolved`() {
        assertThat(provider("\$unknown")).isNull()
        assertThat(provider("uuid")).isNull()
    }
}
