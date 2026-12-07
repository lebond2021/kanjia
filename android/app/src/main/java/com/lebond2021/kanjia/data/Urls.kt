package com.lebond2021.kanjia.data

import java.net.URLEncoder

/**
 * URL helpers shared by the app and the JVM tests. Lens ids look like
 * `14e50f073c83a0d2#2`, and `#` starts a fragment unless it is encoded.
 */
object Urls {

    fun normalize(input: String): String {
        var s = input.trim()
        if (s.isEmpty()) return ""
        if (!s.startsWith("http://") && !s.startsWith("https://")) s = "http://$s"
        while (s.endsWith("/")) s = s.dropLast(1)
        return s
    }

    fun encodeSegment(s: String): String =
        URLEncoder.encode(s, "UTF-8").replace("+", "%20")

    /**
     * The profile lives in the path, not in a query string: ExoPlayer resolves
     * "seg0.m4s" against the media URL and drops the query, so a `?codec=h264`
     * would only apply to the playlist and the segments would arrive as HEVC.
     * height 0 means "copy the source through".
     */
    fun hls(server: String, lens: String, height: Int): String {
        val base = "${normalize(server)}/hls/${encodeSegment(lens)}"
        return if (height <= 0) "$base/index.m3u8" else "$base/h264-$height/index.m3u8"
    }

    /**
     * The ladder playlist. ExoPlayer reads the variants, measures bandwidth and
     * switches on its own, which is why "auto" needs no code in the player.
     * Only the server knows how many rungs exist.
     */
    fun master(server: String, lens: String): String =
        "${normalize(server)}/hls/${encodeSegment(lens)}/master.m3u8"
}
