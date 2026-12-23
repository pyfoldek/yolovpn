package core

import "strings"

// russian are the names of Russian services outside of the Russian zones. Every site under .ru, .su and .рф is one anyway.
var russian = func() map[string]bool {
	m := map[string]bool{}
	for _, d := range strings.Fields(`
vk.com vk.me vk.cc vkvideo.com userapi.com vkuser.net vkuservideo.net vkuseraudio.net vk-portal.net vk-cdn.net vk-apps.com mycdn.me okcdn.com
mail.com.ru my.com mradx.net imgsmail.com icq.com max.team oneme.com
yandex.com yandex.net yandex.st yastatic.net yandexcloud.net yandex.cloud ya.cc webvisor.org kinopoisk.com dzeninfra.com edadeal.io
avito.st avito.com wbstatic.net wb-basket.com wildberries.by ozone.com ozonusercontent.com
2gis.com 2gis.org sberbank.com sber.com tinkoff.com tbank.com tochka.com qiwi.com mts-link.com
gosuslugi.net rustore.com rt.com ria.com tass.com lenta.com rbc.com ivi.tv okko.tv premier.one more.tv smotrim.com wink.tv
boosty.to kaspersky.com drweb.com 1c.com bitrix24.com aeroflot.com tutu.travel
`) {
		m[d] = true
	}
	return m
}()

// isRussian looks at the name of a site.
func isRussian(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	i := strings.LastIndexByte(host, '.')
	if i < 0 {
		return false
	}
	switch host[i+1:] {
	// .рф .рус .дети .москва
	case "ru", "su", "xn--p1ai", "xn--p1acf", "xn--d1acj3b", "xn--80adxhks", "moscow", "tatar":
		return true
	}
	for host != "" {
		if russian[host] {
			return true
		}
		_, host, _ = strings.Cut(host, ".")
	}
	return false
}
