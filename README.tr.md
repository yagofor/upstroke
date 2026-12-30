<h1 align="center">Upstroke</h1>

<p align="center">FL Studio'da üzerinde çalıştığın projede sana yardım eden yapay zekâ asistanı.<br>
<a href="https://github.com/yagofor/upstroke/releases/latest"><b>Windows için indir</b></a> · <a href="README.md">English</a></p>

![Sohbet, önce ve sonrasıyla biten bir değişiklik, önce soran bir adım ve çalışan bir ekip](docs/images/panel.tr.png)

Ne duymak istediğini yaz. Upstroke, FL Studio'da üzerinde çalıştığın projeye bakar, istediğin
değişikliği yapar ve neyi değiştirdiğini gösterir. Claude Code, Codex ya da Antigravity hesabınla çalışır.

- **Projenin içinde çalışır.** Mixer, EQ, yönlendirme, plugin ayarları, kanallar, adımlar, notalar, işaretler, tempo ve fazlası.
- **Önce ve sonra.** Değişikliği dinleyerek karşılaştır, ayarla ya da geri al.
- **Önce sorar.** Sen seçersin: yalnızca baksın, her değişiklikte sorsun (bir türüne o sohbet boyunca izin verebilirsin) ya da serbest çalışıp yalnızca riskli adımda sorsun.
- **Tek model ya da ekip.** Planlayan, yapan ve dinleyen; her birinin modelini sen seçersin.
- **Senin kuralların.** Her projede ya da yalnızca bu dosya adındaki projede.
- **Türkçe ve İngilizce.** Dili kurulumda ya da Ayarlar'da seç; ona istediğin dilde yazabilirsin.
- **Ayak altında durmaz.** FL Studio penceresinde küçük bir düğme ve tek satırlık bir çubuk.

![Tek satırlık çubuk: boşta, sorarken, çalışırken](docs/images/bar.tr.png)

## Kurulum

![Kurulum: tek düğme, hesap seçimi, hazır](docs/images/setup.tr.png)

Windows, [FL Studio](https://www.image-line.com/fl-studio/) ve bir Claude Code, Codex ya da Antigravity hesabı gerekir.

1. [Son sürümden](https://github.com/yagofor/upstroke/releases/latest) `upstroke-setup-….exe` dosyasını indirip aç.
2. **Kur**'a bas. FL Studio'yu bulur, gerekenleri ekler. Windows bir kez izin ister; bu, FL Studio ile konuşmamızı sağlayan küçük MIDI girişi içindir.
3. Hesabını seç. Upstroke o servisin programını kurar ve giriş sayfasını tarayıcında açar.

Düğme FL Studio'nun sağ üstünde çıkar.

> [!NOTE]
> Kurulum dosyası henüz kod imzalı değil, bu yüzden Windows "bilgisayarınızı korudu" diyebilir.
> Dosyayı bu sayfadan indirdiysen **Ek bilgi**, sonra **Yine de çalıştır** de. Dosyayı sürümdeki
> `SHA256SUMS` ile karşılaştırabilirsin.

Yeni sürümler uygulamanın içinde çıkar. İmzası tutmayan güncelleme kurulmaz.
Kaldırmak için Windows Ayarlar, Uygulamalar bölümünü kullan.

## Ayarlar

Hesapları bağla, kuralını yaz, ekip kur, modeli ve ne kadar düşüneceğini seç. Model listesi
hesabından gelir, yeni modeller kendiliğinden görünür.

![Hesap bağlama, kurallar, ekip kurma ve model seçimi](docs/images/settings.tr.png)

## Bilmen iyi olur

- Geliştirme sırasında FL Studio 26.2.1 ile test edildi.
- FL Studio dışarıdan plugin eklemeye, otomasyon çizmeye ve proje açmaya izin vermez. Efekt ya da playlist klibi taşıma, projenin bir **kopyasına** yazılır; kopyayı sen açarsın.
- Nota okumak ve yazmak için piyano rulosunda betiğimizi sen çalıştırırsın. Yerini uygulama gösterir. Ritim, mix ve efektler için gerekmez.
- Büyük değişikliklerden önce projeni kaydet.

## Verilerin

Yazdıkların, kuralların ve modelin projeden okudukları, seçtiğin servise o servisin koşullarıyla
gider. Giriş servisin kendi sayfasında olur; Upstroke şifreni ve anahtarlarını görmez. Upstroke'un
sunucusu yoktur ve hiçbir şey toplamaz. Güncelleme aramak için GitHub'a
bağlanır. Servis eklerken o servisin programını yapımcısından, kurulumda gerekirse WebView2'yi
Microsoft'tan indirir. Güvenlik için nasıl kurulduğu: [docs/security.md](docs/security.md) (İngilizce).

## Lisans

[MIT](LICENSE). Kaynaktan derleme ve katkı [İngilizce sayfada](README.md#build-it-yourself).

Upstroke bağımsız bir projedir. Image-Line, Anthropic, OpenAI ya da Google tarafından yapılmadı,
onaylanmadı ve desteklenmiyor. FL Studio, Image-Line'ın markasıdır. Claude, Codex, Antigravity ve
öbür adlar sahiplerinindir.
