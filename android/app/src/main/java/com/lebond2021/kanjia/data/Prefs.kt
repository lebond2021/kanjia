package com.lebond2021.kanjia.data

import android.content.Context
import android.content.SharedPreferences
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import org.json.JSONArray

/**
 * The session token is the only secret the app holds. It goes into
 * EncryptedSharedPreferences when the keystore works, and into a plain file
 * when it does not (some cheap TV boxes have a broken keystore; losing the
 * token is annoying, crashing at start is worse).
 */
object Prefs {
    private const val FILE = "kanjia"
    private const val RECENT_MAX = 5

    @Volatile
    private var sp: SharedPreferences? = null

    fun init(ctx: Context) {
        if (sp != null) return
        val app = ctx.applicationContext
        sp = try {
            val key = MasterKey.Builder(app)
                .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
                .build()
            EncryptedSharedPreferences.create(
                app, FILE, key,
                EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM
            )
        } catch (t: Throwable) {
            app.getSharedPreferences(FILE + "_plain", Context.MODE_PRIVATE)
        }
    }

    private fun p(): SharedPreferences = sp ?: throw IllegalStateException("Prefs.init was not called")

    var server: String
        get() = p().getString("server", "").orEmpty()
        set(v) = p().edit().putString("server", v).apply()

    var token: String
        get() = p().getString("token", "").orEmpty()
        set(v) = p().edit().putString("token", v).apply()

    var username: String
        get() = p().getString("username", "").orEmpty()
        set(v) = p().edit().putString("username", v).apply()

    /** 720, 1080, or 0 for the original stream. */
    var height: Int
        get() = p().getInt("height", 720)
        set(v) = p().edit().putInt("height", v).apply()

    var muted: Boolean
        get() = p().getBoolean("muted", true)
        set(v) = p().edit().putBoolean("muted", v).apply()

    /** Keep the event stream open in the background and show notifications. */
    var watch: Boolean
        get() = p().getBoolean("watch", true)
        set(v) = p().edit().putBoolean("watch", v).apply()

    fun recent(): List<String> {
        val raw = p().getString("recent", "[]").orEmpty()
        return try {
            val arr = JSONArray(raw)
            (0 until arr.length()).map { arr.getString(it) }
        } catch (t: Throwable) {
            emptyList()
        }
    }

    fun rememberServer(url: String) {
        val clean = Urls.normalize(url)
        if (clean.isEmpty()) return
        val next = LinkedHashSet<String>()
        next += clean
        next += recent().filter { it != clean }
        val arr = JSONArray()
        next.take(RECENT_MAX).forEach { arr.put(it) }
        p().edit().putString("recent", arr.toString()).apply()
    }

    fun clearSession() {
        p().edit().remove("token").apply()
    }
}
