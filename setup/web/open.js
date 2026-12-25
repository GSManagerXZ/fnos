// ready 态同源脚本：只为默认“进入面板”链接填入当前主机和面板端口，不自动导航、不读取查询参数或页面内容。
(function () {
  "use strict";

  var script = document.currentScript;
  if (!script) {
    return;
  }
  var portText = script.getAttribute("data-panel-port") || "";
  if (!/^[0-9]{1,5}$/.test(portText)) {
    return;
  }
  var port = parseInt(portText, 10);
  if (port < 1024 || port > 65535) {
    return;
  }
  var link = document.getElementById("enter-panel");
  if (!link || !link.hasAttribute("data-panel-default")) {
    return;
  }
  var host = location.hostname;
  if (!host) {
    return;
  }
  // IPv6 主机名可能不带方括号。
  if (host.indexOf(":") !== -1 && host.charAt(0) !== "[") {
    host = "[" + host + "]";
  }
  link.setAttribute("href", "http://" + host + ":" + port + "/");
})();
