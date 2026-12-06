package com.lebond2021.kanjia.data

import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject
import java.util.concurrent.TimeUnit

class ApiException(val status: Int, val code: String, message: String) : Exception(message)

object Net {
    val client: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .retryOnConnectionFailure(true)
        .build()

    /** Short timeouts: a scan probes a hundred addresses in parallel. */
    val probe: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(500, TimeUnit.MILLISECONDS)
        .readTimeout(1500, TimeUnit.MILLISECONDS)
        .callTimeout(2500, TimeUnit.MILLISECONDS)
        .retryOnConnectionFailure(false)
        .build()

    /**
     * No read timeout: the event stream is one response that stays open until
     * something goes wrong. A read timeout here would close it every 30 s.
     */
    val stream: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .retryOnConnectionFailure(true)
        .build()
}

class Api(private val server: String, private val token: String? = null) {

    fun get(path: String): JSONObject = exec(Request.Builder().url(Urls.normalize(server) + path).get())

    fun post(path: String, body: JSONObject): JSONObject = exec(
        Request.Builder()
            .url(Urls.normalize(server) + path)
            .post(body.toString().toRequestBody(JSON))
    )

    private fun exec(builder: Request.Builder): JSONObject {
        val req = builder
            .header("Accept", "application/json")
            .apply { if (!token.isNullOrEmpty()) header("Authorization", "Bearer $token") }
            .build()
        Net.client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                var code = ""
                var msg = text.take(200)
                try {
                    val o = JSONObject(text)
                    code = o.optString("code")
                    msg = o.optString("error", msg)
                } catch (_: Throwable) {
                }
                throw ApiException(resp.code, code, msg)
            }
            return if (text.isBlank()) JSONObject() else JSONObject(text)
        }
    }

    companion object {
        val JSON = "application/json; charset=utf-8".toMediaType()

        /** Unauthenticated probe used by the scanner. Returns null when the host is not kanjia. */
        fun probe(server: String): JSONObject? = try {
            val req = Request.Builder()
                .url(Urls.normalize(server) + "/api/version")
                .header("Accept", "application/json")
                .build()
            Net.probe.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) return null
                val o = JSONObject(resp.body?.string().orEmpty())
                if (o.optString("version").isEmpty()) null else o
            }
        } catch (t: Throwable) {
            null
        }
    }
}
