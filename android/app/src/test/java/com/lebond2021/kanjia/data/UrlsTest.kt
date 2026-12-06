package com.lebond2021.kanjia.data

import org.junit.Assert.assertEquals
import org.junit.Test

class UrlsTest {

    @Test
    fun normalizeAddsSchemeAndDropsTrailingSlash() {
        assertEquals("http://192.168.50.20:8600", Urls.normalize(" 192.168.50.20:8600/ "))
        assertEquals("https://cam.local", Urls.normalize("https://cam.local"))
        assertEquals("", Urls.normalize("   "))
    }

    @Test
    fun lensIdsWithHashStayOnePathSegment() {
        assertEquals("14e50f073c83a0d2%232", Urls.encodeSegment("14e50f073c83a0d2#2"))
    }

    @Test
    fun hlsUrlCarriesTheProfile() {
        val lens = "14e50f073c83a0d2#2"
        assertEquals(
            "http://nas:8600/hls/14e50f073c83a0d2%232/index.m3u8?codec=h264&height=720",
            Urls.hls("http://nas:8600", lens, 720)
        )
        assertEquals(
            "http://nas:8600/hls/14e50f073c83a0d2%232/index.m3u8?codec=h264&height=1080",
            Urls.hls("nas:8600", lens, 1080)
        )
        assertEquals(
            "http://nas:8600/hls/14e50f073c83a0d2%232/index.m3u8",
            Urls.hls("nas:8600", lens, 0)
        )
    }
}
