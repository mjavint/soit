(function () {
  "use strict";

  var body = document.body;
  var toggle = document.querySelector(".nav-toggle");
  if (toggle) {
    toggle.addEventListener("click", function () {
      var open = body.classList.toggle("nav-open");
      toggle.setAttribute("aria-expanded", String(open));
    });
  }

  var toc = document.getElementById("page-toc");
  var content = document.querySelector(".content");
  if (toc && content) {
    var headings = Array.prototype.slice.call(content.querySelectorAll("h2, h3"));
    if (headings.length > 0) {
      var list = document.createElement("ul");
      headings.forEach(function (heading, index) {
        if (!heading.id) {
          heading.id = "section-" + (index + 1) + "-" + heading.textContent
            .toLowerCase()
            .replace(/[^a-z0-9\u00c0-\u024f]+/gi, "-")
            .replace(/^-+|-+$/g, "");
        }
        var item = document.createElement("li");
        var link = document.createElement("a");
        link.href = "#" + heading.id;
        link.textContent = heading.textContent.trim();
        if (heading.tagName === "H3") {
          link.classList.add("level-3");
        }
        link.dataset.target = heading.id;
        item.appendChild(link);
        list.appendChild(item);
      });
      toc.replaceChildren(list);

      var links = Array.prototype.slice.call(toc.querySelectorAll("a"));
      function setActive(id) {
        links.forEach(function (link) {
          var active = link.dataset.target === id;
          link.classList.toggle("active", active);
          if (active) {
            link.setAttribute("aria-current", "true");
          } else {
            link.removeAttribute("aria-current");
          }
        });
      }
      if ("IntersectionObserver" in window) {
        var currentId = "";
        var observer = new IntersectionObserver(function (entries) {
          entries.forEach(function (entry) {
            if (entry.isIntersecting) {
              currentId = entry.target.id;
              setActive(currentId);
            }
          });
        }, { rootMargin: "-20% 0px -70% 0px" });
        headings.forEach(function (heading) {
          observer.observe(heading);
        });
      }
    }
  }

  document.querySelectorAll(".content pre").forEach(function (pre) {
    if (pre.querySelector(".copy-button")) return;
    var button = document.createElement("button");
    button.type = "button";
    button.className = "copy-button";
    button.textContent = "Copiar";
    button.setAttribute("aria-label", "Copiar código");
    button.addEventListener("click", function () {
      var code = pre.querySelector("code");
      var text = code ? code.innerText : pre.innerText;
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(function () {
          button.textContent = "Copiado";
          setTimeout(function () { button.textContent = "Copiar"; }, 1600);
        });
      }
    });
    pre.appendChild(button);
  });
})();
