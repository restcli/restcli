package uos.dev.restcli.executor

import com.google.common.truth.Truth.assertThat
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.logging.HttpLoggingInterceptor
import org.junit.jupiter.api.AfterEach
import org.junit.jupiter.api.BeforeEach
import org.junit.jupiter.api.Test
import org.junit.jupiter.params.ParameterizedTest
import org.junit.jupiter.params.provider.EnumSource
import uos.dev.restcli.configs.MessageObfuscator
import uos.dev.restcli.parser.Request
import uos.dev.restcli.parser.RequestMethod
import okio.Buffer
import okio.GzipSink
import okio.buffer

class OkhttpRequestExecutorTest {
    private lateinit var server: MockWebServer

    private val executor = OkhttpRequestExecutor(
        logLevel = HttpLoggingInterceptor.Level.NONE,
        obfuscator = object : MessageObfuscator {
            override fun obfuscate(message: String): String = message
        },
        insecure = false,
        requestTimeout = 5000,
    )

    @BeforeEach
    fun setUp() {
        server = MockWebServer().apply { start() }
    }

    @AfterEach
    fun tearDown() {
        server.shutdown()
    }

    @ParameterizedTest
    @EnumSource(value = RequestMethod::class, names = ["POST", "PUT", "PATCH"])
    fun `sends an empty body when the request has no body`(method: RequestMethod) {
        server.enqueue(MockResponse().setResponseCode(200))

        val response = executor.execute(Request(method = method, requestTarget = server.url("/").toString()))

        assertThat(response.code).isEqualTo(200)
        val recorded = server.takeRequest()
        assertThat(recorded.method).isEqualTo(method.name)
        assertThat(recorded.bodySize).isEqualTo(0)
    }

    @Test
    fun `decompresses a gzip body when the request sets Accept-Encoding`() {
        val json = """{"valid": "JSON"}"""
        val gzipped = Buffer().also { buffer -> GzipSink(buffer).buffer().use { it.writeUtf8(json) } }
        server.enqueue(
            MockResponse()
                .setHeader("Content-Type", "application/json")
                .setHeader("Content-Encoding", "gzip")
                .setBody(gzipped)
        )

        val response = executor.execute(
            Request(
                requestTarget = server.url("/").toString(),
                headers = mapOf("Accept-Encoding" to "gzip, deflate, br")
            )
        )

        assertThat(response.header("Content-Encoding")).isNull()
        assertThat(response.body?.string()).isEqualTo(json)
    }
}
