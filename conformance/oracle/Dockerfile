# The reference node release that supplies expected values. Changing this line is
# the only edit needed to move to another release.
FROM ergoplatform/ergo:v6.0.9@sha256:348a9017dd27aaed65fc0531443f4b33a27887eaf2e8063e2d97f5254435528e AS reference

FROM eclipse-temurin:11-jdk@sha256:a03ee444ecf147b139b84f7b920ce004a4197a3fae368c7a9ddf01e76e0ed339
WORKDIR /oracle
ADD --checksum=sha256:c88676d75c69721b717ea6c441ece04fff262abab9d210a2936abc2be3731fa2 \
  https://repo1.maven.org/maven2/org/scala-lang/scala-compiler/2.12.20/scala-compiler-2.12.20.jar scalac/
ADD --checksum=sha256:5f1914cdc7a70580ea6038d929ebb25736ecf2234f677e2d47f8a4b2bc81e1fb \
  https://repo1.maven.org/maven2/org/scala-lang/scala-reflect/2.12.20/scala-reflect-2.12.20.jar scalac/
ADD --checksum=sha256:4d8a8f984cce31a329a24f10b0bf336f042cb62aeb435290a1b20243154cfccb \
  https://repo1.maven.org/maven2/org/scala-lang/scala-library/2.12.20/scala-library-2.12.20.jar scalac/
COPY --from=reference /home/ergo/ergo.jar ergo.jar
COPY Oracle.scala ./
RUN mkdir classes && java -cp 'scalac/*' scala.tools.nsc.Main \
  -deprecation -Xfatal-warnings -cp ergo.jar -d classes Oracle.scala
# Without the flag, Java drops the message of an error that it has thrown often.
ENTRYPOINT ["java", "-XX:-OmitStackTraceInFastThrow", "-cp", "classes:ergo.jar", "Oracle"]
