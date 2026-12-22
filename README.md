# Jahirul Download Manager

নিজের ব্যবহারের জন্য বানানো ছোট download manager। IDM-এর মতো segmented fast download, browser থেকে delay ছাড়া link ধরা, আর pause/resume। বাড়তি option নেই, শুধু download।

A small personal download manager: fast segmented downloads, instant browser link capture with no delay, pause and resume. Nothing else.

## চালানো / Run

1. Zip টা unzip করুন। / Unzip the package.
2. `start.bat` double-click করুন। Browser-এ manager খুলে যাবে। / Double-click `start.bat`. The manager opens in your browser.
3. Chrome-এ extension বসান: address bar-এ `chrome://extensions` লিখুন, ডানদিকে **Developer mode** on করুন, **Load unpacked** চেপে এই folder-এর ভেতরের `extension` folder টা select করুন। / Install the extension: open `chrome://extensions`, turn on **Developer mode**, click **Load unpacked**, select the `extension` folder inside this package.

ব্যস। এরপর Chrome-এ যেকোনো download-এ click করলেই manager ধরে নেবে, browser নিজে download শুরু করবে না। Manager বন্ধ থাকলে download Chrome দিয়েই হবে, কিছু হারাবে না।

Done. After that, clicking any download in Chrome hands it to the manager instantly. If the manager is not running, Chrome downloads normally. Nothing is lost.

## ব্যবহার / Use

- Link paste করে **Add** চাপলেও download শুরু হবে। / Paste a link and press **Add** to download manually.
- প্রতিটা download-এ Pause, Resume, Remove আছে। / Each download has Pause, Resume, Remove.
- Download folder আর connection সংখ্যা (1–32) উপরের settings row থেকে বদলানো যায়। Connection বেশি মানে segmented speed বেশি। / Change the download folder and connection count (1–32) in the settings row. More connections means faster segmented downloads.
- বন্ধ করতে **Shutdown** button বা `stop.bat`। / Stop with the **Shutdown** button or `stop.bat`.
- Extension-এর icon-এ click করলে status দেখা যাবে, আর interception on/off করা যাবে। / Click the extension icon for status and the interception on/off toggle.

## ভেতরে যা আছে / Inside

- `aria2c.exe` — aria2 download engine (open source, GPL; license: `aria2-LICENSE.txt`)
- `node.exe` — Node.js runtime (license: `node-LICENSE.txt`), কিছু install করা লাগে না / nothing to install
- `server.js`, `ui.html` — manager app, শুধু নিজের PC-তে চলে (127.0.0.1), বাইরে কোনো data পাঠায় না / runs only on your PC, sends no data anywhere
- `extension/` — Chrome extension

## সীমা / Limits

- Video grabber নেই। YouTube জাতীয় streaming video ধরবে না, সরাসরি file download ধরবে। / No video grabber. It captures direct file downloads, not streaming video.
- খুব ছোট file হলে browser শেষ করে ফেলতে পারে ধরার আগেই, তখন file দুই জায়গায় থাকতে পারে। / A very small file may finish in Chrome before capture; it can then exist twice.
- Login করা site-এর download-এ cookie পাঠানো হয়, তবু কিছু site-এ কাজ নাও করতে পারে। / Cookies are forwarded for logged-in sites, but a few sites may still refuse.
