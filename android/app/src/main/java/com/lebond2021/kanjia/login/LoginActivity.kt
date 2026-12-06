package com.lebond2021.kanjia.login

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.text.InputType
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import com.lebond2021.kanjia.R
import com.lebond2021.kanjia.board.BoardActivity
import com.lebond2021.kanjia.data.Api
import com.lebond2021.kanjia.data.ApiException
import com.lebond2021.kanjia.data.Prefs
import com.lebond2021.kanjia.data.Urls
import org.json.JSONObject
import java.util.concurrent.Executors

class LoginActivity : Activity() {

    private val io = Executors.newSingleThreadExecutor()
    private lateinit var server: EditText
    private lateinit var user: EditText
    private lateinit var pass: EditText
    private lateinit var code: EditText
    private lateinit var status: TextView
    private lateinit var submit: Button

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Prefs.init(this)
        setContentView(build())
        server.setText(intent.getStringExtra("server") ?: Prefs.server)
        user.setText(Prefs.username)
        if (Prefs.username.isNotEmpty()) pass.requestFocus()
    }

    override fun onDestroy() {
        io.shutdownNow()
        super.onDestroy()
    }

    private fun build(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_VERTICAL
            setBackgroundColor(getColor(R.color.bg))
            setPadding(dp(32), dp(24), dp(32), dp(24))
        }
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = GradientDrawable().apply {
                cornerRadius = dp(16).toFloat()
                setColor(getColor(R.color.tile))
            }
            setPadding(dp(24), dp(22), dp(24), dp(22))
        }

        card.addView(label("登录看家", 22f, R.color.text, true))
        card.addView(label("填一次，之后记住这台服务器", 13f, R.color.dim, false).apply {
            setPadding(0, dp(4), 0, dp(16))
        })

        server = field("服务器", Prefs.server.ifEmpty { "192.168.50.20:8600" }, false)
        user = field("用户名", Prefs.username.ifEmpty { "admin" }, false)
        pass = field("密码", "", true)
        code = field("动态验证码（可选）", "", false).apply {
            inputType = InputType.TYPE_CLASS_NUMBER
            visibility = View.GONE
        }
        card.addView(server)
        card.addView(user)
        card.addView(pass)
        card.addView(code)

        status = label("", 13f, R.color.warn, false).apply {
            setPadding(0, dp(10), 0, dp(6))
        }
        card.addView(status)

        submit = Button(this).apply {
            text = "登录"
            isAllCaps = false
            setTextColor(getColor(R.color.bg))
            background = GradientDrawable().apply {
                cornerRadius = dp(10).toFloat()
                setColor(getColor(R.color.accent))
            }
            setOnClickListener { login() }
        }
        card.addView(submit, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(48)))
        root.addView(card)

        val scroll = ScrollView(this).apply {
            addView(root, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT))
        }
        return scroll
    }

    private fun login() {
        val srv = Urls.normalize(server.text.toString())
        val u = user.text.toString().trim()
        val p = pass.text.toString()
        if (srv.isEmpty() || u.isEmpty() || p.isEmpty()) {
            status.text = "服务器、用户名和密码都要填"
            return
        }
        submit.isEnabled = false
        status.setTextColor(getColor(R.color.dim))
        status.text = "正在连接 $srv …"
        io.execute {
            try {
                val body = JSONObject()
                    .put("username", u)
                    .put("password", p)
                val c = code.text.toString().trim()
                if (c.isNotEmpty()) body.put("code", c)
                val res = Api(srv).post("/api/auth/login", body)
                Prefs.server = srv
                Prefs.username = u
                Prefs.token = res.optString("token")
                Prefs.rememberServer(srv)
                runOnUiThread {
                    if (res.optBoolean("must_change_password")) {
                        askNewPassword(srv, u, p)
                    } else {
                        openBoard()
                    }
                }
            } catch (e: ApiException) {
                runOnUiThread { onApiError(e) }
            } catch (t: Throwable) {
                runOnUiThread {
                    submit.isEnabled = true
                    status.setTextColor(getColor(R.color.bad))
                    status.text = "连不上 $srv（${t.message ?: t.javaClass.simpleName}）"
                }
            }
        }
    }

    private fun onApiError(e: ApiException) {
        submit.isEnabled = true
        status.setTextColor(getColor(R.color.bad))
        when (e.code) {
            "totp_required" -> {
                code.visibility = View.VISIBLE
                code.requestFocus()
                status.setTextColor(getColor(R.color.warn))
                status.text = "这个账号开了两步验证，填一下 6 位动态码"
            }
            "totp_invalid" -> status.text = "动态码不对"
            "locked" -> status.text = "试错太多次，账号临时锁了，过一会儿再试"
            "unauthorized" -> status.text = "用户名或密码不对"
            else -> status.text = "${e.message}（HTTP ${e.status}）"
        }
        if (e.code != "totp_required") pass.setText("")
    }

    private fun askNewPassword(srv: String, u: String, old: String) {
        val first = EditText(this).apply {
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
            hint = "新密码"
        }
        val second = EditText(this).apply {
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
            hint = "再输一次"
        }
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(24), dp(8), dp(24), 0)
            addView(first)
            addView(second)
        }
        AlertDialog.Builder(this)
            .setTitle("先改个密码")
            .setMessage("这台服务器还要求改初始密码，改完就能进看板。")
            .setView(box)
            .setCancelable(false)
            .setPositiveButton("保存") { _, _ ->
                val a = first.text.toString()
                val b = second.text.toString()
                if (a.length < 8 || a != b) {
                    status.text = "两次输入要一致，至少 8 位"
                    askNewPassword(srv, u, old)
                    return@setPositiveButton
                }
                io.execute {
                    try {
                        Api(srv, Prefs.token).post(
                            "/api/auth/password",
                            JSONObject().put("old", old).put("new", a)
                        )
                        runOnUiThread { openBoard() }
                    } catch (t: Throwable) {
                        runOnUiThread {
                            status.setTextColor(getColor(R.color.bad))
                            status.text = "改密码失败：${t.message}"
                        }
                    }
                }
            }
            .show()
    }

    private fun openBoard() {
        submit.isEnabled = true
        if (Prefs.watch) com.lebond2021.kanjia.service.EventService.start(this)
        startActivity(Intent(this, BoardActivity::class.java))
        finish()
    }

    private fun field(hint: String, value: String, password: Boolean): EditText =
        EditText(this).apply {
            this.hint = hint
            setText(value)
            setSingleLine(true)
            setTextColor(getColor(R.color.text))
            setHintTextColor(getColor(R.color.dim))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
            if (password) inputType =
                InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
            background = GradientDrawable().apply {
                cornerRadius = dp(8).toFloat()
                setColor(getColor(R.color.bg))
                setStroke(dp(1), getColor(R.color.dim))
            }
            setPadding(dp(12), dp(10), dp(12), dp(10))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT
            ).apply { bottomMargin = dp(10) }
        }

    private fun label(s: String, size: Float, color: Int, bold: Boolean): TextView =
        TextView(this).apply {
            text = s
            setTextSize(TypedValue.COMPLEX_UNIT_SP, size)
            setTextColor(getColor(color))
            if (bold) setTypeface(typeface, android.graphics.Typeface.BOLD)
        }

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()
}
