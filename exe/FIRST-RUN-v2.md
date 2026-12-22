# প্রথমবার চালানোর guide — v2.0 (.exe version)

Jahirul Download Manager v2.0। আগের start.bat version টা আর লাগবে না। এখন একটাই file: JahirulDM.exe।

Cmd window নেই। Browser tab বন্ধ করলেও download বন্ধ হবে না। Manager টা ঘড়ির পাশের tray icon থেকে চলতে থাকে।

## ধাপ 1: Zip খুলুন

Zip file-এর উপর right-click করে Extract All দিন।

Folder টা এমন জায়গায় রাখুন যেখানে পরে খুঁজে পাবেন। Desktop বা Documents ভালো।

## ধাপ 2: JahirulDM.exe চালান

Folder-এ ঢুকে JahirulDM.exe-তে double-click করুন।

Manager-এর window নিজে খুলে যাবে। কোনো কালো cmd window আসবে না।

### SmartScreen এলে

"Windows protected your PC" লেখা আসতে পারে।

তখন More info চেপে Run anyway দিন।

এটা আসে কারণ file টা নতুন আর digital signature নেই।

### Firewall prompt এলে

Windows Firewall Allow access চাইতে পারে।

Private network-এ Allow access দিন।

Manager শুধু নিজের PC-র ভেতরে চলে, 127.0.0.1 ঠিকানায়। বাইরে কোনো data পাঠায় না।

## ধাপ 3: Tray icon চিনুন

Manager চালু হলে ঘড়ির পাশে tray-তে icon আসবে। Icon না দেখলে উপরের তীর চিহ্নে click করে hidden icon গুলোর ভেতর দেখুন।

- Icon-এ click করলে manager window আবার খুলবে।
- Window বন্ধ করে দিলেও download চলতে থাকবে। Manager বন্ধ হবে না।
- পুরোপুরি বন্ধ করতে icon-এ right-click করে Exit দিন।
- Right-click menu-তে Start with Windows on করলে PC চালু হলেই manager নিজে চালু হবে।

আবার JahirulDM.exe-তে double-click করলেও নতুন করে আরেকটা চালু হবে না, আগের window টাই খুলবে।

## ধাপ 4: Chrome extension বসান

আগের version-এর extension বসানো থাকলে এই ধাপ বাদ দিন। Extension একই আছে, আবার বসাতে হবে না।

Chrome-এর address bar-এ chrome://extensions লিখুন।

ডানদিকে Developer mode on করুন।

Load unpacked চেপে এই folder-এর ভেতরের extension folder টা select করুন।

Extension-এর icon টা toolbar-এ pin করে রাখুন।

Icon-এর উপর OFF লেখা থাকলে manager বন্ধ আছে। তখন Chrome নিজেই download করবে, কিছু হারাবে না। Manager চালু থাকলে OFF লেখা থাকবে না।

## ধাপ 5: Test

প্রথমে Chrome-এ যেকোনো একটা file download-এ click করুন।

Manager ধরে নিলে Chrome-এর download bar-এ file টা আসবে না, manager-এর list-এ আসবে। Link paste করা লাগবে না, নিজে নিজেই ধরবে।

তারপর manager window টা বন্ধ করে দিন। Download চলতে থাকার কথা। Tray icon-এ click করে window আবার খুলে দেখুন download এগিয়েছে কিনা।

Speed test করতে চাইলে manager-এর Add box-এ এই link টা paste করুন।

https://fsn1-speed.hetzner.com/100MB.bin

মাঝখানে Pause চাপুন। তারপর Resume চাপুন। Download সেখান থেকেই আবার শুরু হওয়ার কথা, শুরু থেকে না।

Test শেষ হলে 100MB.bin file টা delete করে দিলেই হবে।

## Speed নিয়ে সৎ কথা

Server যদি প্রতি connection-এ speed আটকে রাখে, 16 connection-এ বড় তফাৎ আসবে। আমার test-এ 64 MB file এক connection-এ 32.4 second, 16 connection-এ 2.3 second লেগেছে।

আপনার internet line নিজেই যদি speed আটকে রাখে, তফাৎ কম হবে।

দুটোই স্বাভাবিক। আসল ফল আপনার PC আর line-এই বোঝা যাবে।

## সমস্যা হলে যা পাঠাবেন

Tray icon-এ right-click করে Open Log Folder দিন। ওই folder-এর jdm.log file টা পাঠিয়ে দিন।

কোন ধাপে আটকেছে তার screenshot দিলে আরও ভালো।

Extension icon-এ OFF লেখা আছে কিনা সেটাও জানাবেন।

## পুরোনো version

v1.1-এর folder টা delete করে দিলেই হবে। Download করা file গুলো Downloads folder-এ থাকে, ওগুলো যাবে না।
