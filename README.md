<p align="center"><img src="docs/icon.svg" width="120" alt="YoloVPN"></p>

<h1 align="center">YoloVPN</h1>

<p align="center">VPN, в котором у каждого приложения свой маршрут:<br>быстрый, через два сервера, напрямую или никакого</p>

<p align="center">
  <img src="https://img.shields.io/badge/Android-10%2B-3DDC84?style=for-the-badge&logo=android&logoColor=white" alt="Android: 10+">
</p>

<p align="center"><a href="https://yolo.pyfold.org"><b>Скачать APK</b></a></p>

<p align="center">
  <img src="docs/screens/home.webp" width="24%" alt="Главная">
  <img src="docs/screens/rooms.webp" width="24%" alt="Комнаты">
  <img src="docs/screens/servers.webp" width="24%" alt="Серверы">
  <img src="docs/screens/light.webp" width="24%" alt="Светлая тема">
</p>

## Возможности

- **Комнаты.** Приложения раскладываются по четырём маршрутам: «Быстрая», «Тихая» через два сервера, «Прямая» мимо VPN и «Глухая» без интернета
- **Свои серверы.** AmneziaWG и Xray, импорт по ссылке, установка сервера по SSH прямо из приложения
- **Шифрованный DNS** и проверка соединения
- **Оформление.** Material You, палитры, скругление и плотность

## Чего VPN не делает

- Владелец сервера видит, к каким адресам идут подключения
- «Прямая» комната идёт мимо VPN
- Пока туннель не поднят, трафик останавливает только системная настройка «Блокировать соединения без VPN»

## Как устроен

| Папка | Что внутри |
|---|---|
| `core/` | ядро на Go: диспетчер, AmneziaWG, Xray, DNS, импорт, сервер (`cmd/yoloserver`) и его установка по SSH |
| `tunnel/` | служба VPN в отдельном процессе и зашифрованные настройки |
| `design/` | палитра, пружины, компоненты |
| `app/` | экраны |

## Сборка

```bash
tools/core.sh
./gradlew :app:assembleDebug
```

APK собирает и GitHub Actions. Снимки экранов рисует `ScreensTest`. Проверить ссылку с компьютера:

```bash
cd core && go run ./cmd/yolotool -check файл
```
