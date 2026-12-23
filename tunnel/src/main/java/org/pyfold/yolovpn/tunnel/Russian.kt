package org.pyfold.yolovpn.tunnel

/** Russian apps, known by the names of their packages. They stay outside of the VPN: many of them refuse to work in one. */
object Russian {
    private val starts = listOf("ru.", "com.yandex.", "com.vk.", "com.vkontakte.", "com.avito.", "com.wildberries.", "com.sber", "com.tinkoff.", "com.idamob.tinkoff.", "su.")
    private val names = setOf(
        "com.uma.musicvk", "com.my.mail", "com.my.games.vendorapp", "com.icq.mobile.client", "com.dartit.RTcabinet",
        "com.kinopoisk", "com.punicapp.whoosh", "com.octopod.russianpost.client.android", "com.openbank", "com.ftband.tochka",
        "com.bankspb", "com.bssys.mbcphone.russia", "com.icemobile.lenta.prod", "com.mts.who_calls", "com.gazprombank.android.mobilebank.app",
        "com.zenmoney.android", "com.rostel", "com.logistic.sdek", "com.deliveryclub", "com.platfomni.gloria", "com.allgoritm.youla",
        "com.egspace.aeroflot", "com.oneme.app", "com.rutube.app", "com.ozon.app.android", "com.ozon", "com.citymobil", "com.taxsee.taxsee",
        "logo.com.mbanking", "im.max.app", "tv.okko.androidtv", "io.sberdevices.salute", "tv.more", "tv.premier",
        "cz.aeroflot", "com.dodopizza.app", "com.apteka.ru", "com.hh.android",
    )

    fun app(name: String) = name in names || starts.any(name::startsWith)
}

/** The apps with a room of their own: those that the user has moved and the Russian ones, which are outside by themselves. */
fun Settings.placed(installed: Iterable<String>): Map<String, String> {
    val direct = if (russian) rooms.firstOrNull { it.kind == Room.DIRECT }?.id else null
    if (direct == null) return apps
    return installed.filter { it !in apps && Russian.app(it) }.associateWith { direct } + apps
}
