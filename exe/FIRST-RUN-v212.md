# প্রথমবার চালানোর guide — v2.1.2 (YouTube video download সহ)

Jahirul Download Manager v2.1.2। একটাই file: JahirulDM.exe। Cmd window নেই, window বন্ধ করলেও download চলতে থাকে, আর YouTube video-তে IDM-এর মতো Download button আসে।

## পুরোনো version থেকে update করলে

আগের version tray-তে চললেও নতুন JahirulDM.exe চালালেই সে নিজে পুরোনোটা বন্ধ করে জায়গা নিয়ে নেবে। আলাদা করে Exit দিতে হবে না।

Manager page-এর উপরে v2.1.2 লেখা দেখলেই বুঝবেন নতুনটাই চলছে।

Extension icon-এ OLD লেখা এলে বুঝবেন পুরোনো app চলছে। তখন নতুন exe টা একবার চালিয়ে দিন।

আগের version-এ YouTube link থেকে watch নামে কোনো download এসে থাকলে সেগুলো Remove করে দিন। ওগুলো video না, page-এর file। নতুন version-এ YouTube link দিলে সরাসরি video নামবে।

## ধাপ 1: Folder টা ঠিক জায়গায় রাখুন

Zip file-এর উপর right-click করে Extract All দিন।

Folder টা Documents-এ রাখুন। এই folder টা পরে আর সরাবেন না, delete-ও করবেন না। Extension টা এই folder থেকেই চলে, folder সরালে extension-এ ERR_FILE_NOT_FOUND error আসবে।

## ধাপ 2: JahirulDM.exe চালান

Folder-এ ঢুকে JahirulDM.exe-তে double-click করুন।

Manager-এর window নিজে খুলে যাবে। ঘড়ির পাশে tray-তে icon আসবে। Icon না দেখলে উপরের তীর চিহ্নে click করে hidden icon গুলোর ভেতর দেখুন।

### SmartScreen এলে

"Windows protected your PC" লেখা আসতে পারে। More info চেপে Run anyway দিন। File টা নতুন আর digital signature নেই বলে এটা আসে।

### Firewall prompt এলে

Private network-এ Allow access দিন। Manager শুধু নিজের PC-র ভেতরে চলে, বাইরে data পাঠায় না।

## ধাপ 3: Extension বসান (আগেরটা থাকলে বদলাতে হবে)

আগের version-এর extension থাকলে প্রথমে সেটা সরাতে হবে, নাহলে নতুন video button আসবে না।

Chrome-এর address bar-এ chrome://extensions লিখুন।

Jahirul DM-এর পুরোনো entry টা Remove করুন।

ডানদিকে Developer mode on করুন।

Load unpacked চেপে Documents-এর এই folder-এর ভেতরের extension folder টা select করুন।

Icon টা toolbar-এ pin করুন। Icon-এ OFF লেখা থাকলে manager বন্ধ আছে, তখন JahirulDM.exe চালান।

## ধাপ 4: YouTube video download

YouTube-এ যেকোনো video খুলুন। Video-র উপরের ডানদিকে Download button আসবে। আগে থেকে খোলা YouTube tab-এ button না এলে page টা একবার refresh করুন।

Button-এ click করলে quality list আসবে: 1080p, 720p, 480p, 360p, Audio। Video অনুযায়ী list বদলাতে পারে, যেই quality video টাতে আছে সেগুলোই দেখাবে।

Quality-তে click করলেই download শুরু হবে। Progress manager window-তে দেখা যাবে। সেখান থেকে Pause, Resume, Remove করা যাবে।

Download করা video Downloads folder-এ যাবে, sound সহ একটাই file হবে।

YouTube ছাড়াও অন্য অনেক video site-এ একই button কাজ করবে।

## ধাপ 5: সাধারণ download test

Chrome-এ যেকোনো file download-এ click করুন। Manager ধরে নিলে file টা Chrome-এর download bar-এ না এসে manager-এর list-এ আসবে। Link paste করা লাগবে না।

Manager window টা বন্ধ করে দিন। Download চলতে থাকার কথা। Tray icon-এ click করে window আবার খুলে দেখুন।

Speed test করতে চাইলে manager-এর Add box-এ এই link টা paste করুন।

https://fsn1-speed.hetzner.com/100MB.bin

## Tray menu

Tray icon-এ right-click করলে পাবেন:

- Open Manager: manager window খুলবে
- Open Downloads Folder: download-এর folder খুলবে
- Open Log Folder: jdm.log-এর folder খুলবে
- Start with Windows: on করলে PC চালু হলেই manager নিজে চালু হবে
- Update Video Engine: YouTube download কখনো বন্ধ হয়ে গেলে এটা চাপুন। YouTube মাঝে মাঝে ভেতরের নিয়ম বদলায়, update-এ ঠিক হয়ে যায়
- Exit: manager পুরোপুরি বন্ধ হবে। Exit দিলে extension আর download ধরবে না, Chrome নিজেই download করবে

Window বন্ধ করা আর Exit দেওয়া এক না। Window বন্ধ করলে manager tray-তে চলতেই থাকে।

## Speed নিয়ে সৎ কথা

Server প্রতি connection-এ speed আটকালে 16 connection-এ বড় তফাৎ আসবে। Line নিজেই speed আটকালে তফাৎ কম হবে। দুটোই স্বাভাবিক।

YouTube download-এর speed YouTube-এর server-এর উপর নির্ভর করে, quality অনুযায়ী সময় বদলাবে।

## সমস্যা হলে যা পাঠাবেন

Tray icon-এ right-click করে Open Log Folder দিন। jdm.log file টা পাঠিয়ে দিন।

কোন ধাপে আটকেছে তার screenshot দিলে আরও ভালো।

Extension icon-এ OFF লেখা আছে কিনা, আর chrome://extensions-এ Jahirul DM-এর নিচে কোনো error লেখা আছে কিনা, সেটাও জানাবেন।

## v2.1.2-এ নতুন যা ঠিক হলো

- পুরোনো version-এর exe ভুল করে চালালেও চলমান নতুন version সরে যাবে না। পুরোনোটা শুধু নতুনটার page খুলে দেবে।
- Video download Pause করে সঙ্গে সঙ্গে Resume চাপলেও download আবার চলবে। আগের মতো Resume চাপটা হারিয়ে যাবে না।
- File download-এর engine কোনো কারণে বন্ধ থাকলেও video download গুলো list-এ দেখা যাবে, Pause/Resume-ও করা যাবে।
