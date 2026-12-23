package core

import "strings"

// trackers are well known measuring and advertising networks. Kept short on purpose: every line is a host whose
// absence does not break the apps themselves.
var trackers = strings.Fields(`
app-measurement.com google-analytics.com googletagmanager.com doubleclick.net googlesyndication.com
googleadservices.com adservice.google.com crashlytics.com appsflyer.com appsflyersdk.com adjust.com adjust.io
adj.st kochava.com singular.net branch.io app.link amplitude.com mixpanel.com segment.io segment.com
flurry.com unityads.unity3d.com ads.unity3d.com applovin.com applvn.com vungle.com ironsrc.com ironsrc.mobi
supersonicads.com inmobi.com chartboost.com tapjoy.com adcolony.com mopub.com moatads.com scorecardresearch.com
criteo.com criteo.net taboola.com outbrain.com hotjar.com fullstory.com mouseflow.com clarity.ms
an.facebook.com graph-ads.facebook.com pixel.facebook.com analytics.tiktok.com ads.tiktok.com
mc.yandex.ru appmetrica.yandex.ru appmetrica.yandex.com appmetrica.yandex.net an.yandex.ru adfox.ru
top-fwz1.mail.ru ad.mail.ru target.my.com tns-counter.ru counter.yadro.ru
amazon-adsystem.com device-metrics-us.amazon.com pubmatic.com rubiconproject.com openx.net bidswitch.net
casalemedia.com smaato.net startappservice.com startapp.com mintegral.com rayjump.com pangle.io pangleglobal.com
onesignal-analytics.com leanplum.com clevertap-prod.com webengage.com moengage.com
`)

type filter struct{ block, allow map[string]bool }

func newFilter(c *Config) *filter {
	f := &filter{map[string]bool{}, map[string]bool{}}
	add := func(m map[string]bool, l []string) {
		for _, d := range l {
			if d = strings.Trim(strings.ToLower(strings.TrimSpace(d)), ".*"); d != "" {
				m[d] = true
			}
		}
	}
	if c.Trackers {
		add(f.block, trackers)
	}
	add(f.block, c.Block)
	add(f.allow, c.Allow)
	return f
}

// blocked looks for the name and everything above it; the longest entry decides.
func (f *filter) blocked(name string) bool {
	for name != "" {
		if f.allow[name] {
			return false
		}
		if f.block[name] {
			return true
		}
		_, name, _ = strings.Cut(name, ".")
	}
	return false
}
