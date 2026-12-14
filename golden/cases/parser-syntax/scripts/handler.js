client.test("external script ran", function () {
  client.assert(response.body.slideshow.title === "Sample Slide Show", "title");
});
client.global.set("fromExternal", response.body.slideshow.author);
