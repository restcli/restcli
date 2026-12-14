package uos.dev.restcli.parser

import java.time.Instant
import java.time.temporal.ChronoUnit
import java.util.*
import kotlin.random.Random

interface DynamicVariableProvider {
    /**
     * Gets the dynamic variable with [name].
     * The dynamic variable **MUST** start with `$` character.
     * The `null` value will be returned if the dynamic variable is not supported or the variable
     * not start with `$`.
     */
    operator fun invoke(name: String): String?
}

class DynamicVariableProviderImpl : DynamicVariableProvider {
    override operator fun invoke(name: String): String? {
        val isDynamicVariableName = name.startsWith("$")
        if (!isDynamicVariableName) {
            return null
        }
        val nameWithoutDollarPrefix = name.removePrefix("$")
        val factory = DYNAMIC_VARIABLE_FACTORIES[nameWithoutDollarPrefix] ?: return null
        return factory()
    }

    companion object {
        private const val ALPHABET = "abcdefghijklmnopqrstuvwxyz"

        private fun randomUuid(): String = UUID.randomUUID().toString()
        private fun randomInt(): String = Random.nextInt(0, 1000).toString()
        private fun randomFloat(): String = (Random.nextDouble() * 1000).toString()
        private fun randomEmail(): String {
            fun word(length: Int) = (1..length).map { ALPHABET.random() }.joinToString("")
            return "${word(8)}@${word(6)}.com"
        }

        // Names follow the IntelliJ HTTP client:
        // https://www.jetbrains.com/help/idea/exploring-http-syntax.html#dynamic-variables
        private val DYNAMIC_VARIABLE_FACTORIES: Map<String, () -> String> = mapOf(
            // A new UUID-v4, e.g. e9e87c05-82eb-4522-bc47-f0fcfdde4cab
            "uuid" to ::randomUuid,
            "random.uuid" to ::randomUuid,

            // The current Unix timestamp in seconds, e.g. 1563362218
            "timestamp" to { (System.currentTimeMillis() / 1000).toString() },

            // The current UTC time in ISO-8601, e.g. 2019-10-30T13:13:15.123Z
            "isoTimestamp" to { Instant.now().truncatedTo(ChronoUnit.MILLIS).toString() },

            // A random integer between 0 and 1000, e.g. 123
            "randomInt" to ::randomInt,
            "random.integer" to ::randomInt,

            // A random floating point number between 0 and 1000, e.g. 123.456
            "random.float" to ::randomFloat,

            // A random email address, e.g. abcdefgh@abcdef.com
            "random.email" to ::randomEmail,
        )
    }
}
